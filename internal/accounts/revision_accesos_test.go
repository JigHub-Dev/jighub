package accounts_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
)

// hace200dias envejece la organización y lo que dio acceso en ella. La auditoría no se toca: quien hizo algo al montar el
// entorno (mante, dueno, admin) sigue contando como que la usó; lector y fuera no hicieron nada.
func (e *env) hace200dias(t *testing.T) {
	t.Helper()
	for _, sql := range []string{
		"UPDATE organizations SET created_at = now() - interval '200 days'",
		"UPDATE org_members SET created_at = now() - interval '200 days'",
		"UPDATE project_roles SET created_at = now() - interval '200 days'",
	} {
		if _, err := e.pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(sql, err)
		}
	}
}

func revisado(r accounts.AccessReview, cuenta string) (accounts.ReviewItem, bool) {
	i := slices.IndexFunc(r.Accounts, func(x accounts.ReviewItem) bool { return x.Account == cuenta })
	if i < 0 {
		return accounts.ReviewItem{}, false
	}
	return r.Accounts[i], true
}

func TestRevisionDeAccesos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dueno := e.caller(e.owner)
	nada := accounts.ReviewTools{}
	if err := e.svc.SetProjectUserRoleUntil(ctx, dueno, e.proj, "fuera", authz.RoleReader, enUnMes()); err != nil {
		t.Fatal(err)
	}

	// Lo recién dado no entra, aunque no se haya usado.
	r, err := e.svc.Review(ctx, dueno, e.org, 0, nada)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Accounts) != 0 || r.Days != accounts.ReviewDays || !r.Remind {
		t.Fatalf("recién dado: %+v", r)
	}
	_, err = e.svc.Review(ctx, dueno, e.org, 5, nada)
	wantKind(t, err, accounts.KindInvalid, "un plazo demasiado corto")

	e.hace200dias(t)
	// Quien hizo algo hace poco no sale.
	if err := audit.Record(ctx, e.q, audit.Event{OrgID: &e.org.ID, Action: audit.AccessReportExported, ResourceKind: "org", ResourceID: "acme"}.By(authz.ActorOf(e.maint))); err != nil {
		t.Fatal(err)
	}
	r, err = e.svc.Review(ctx, dueno, e.org, 0, nada)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := revisado(r, "mante"); ok {
		t.Error("mante usó la organización hace poco")
	}
	lector, ok := revisado(r, "lector")
	if !ok || lector.LastUsed != nil || lector.Blocked != "" {
		t.Fatalf("lector sin uso: %+v", lector)
	}
	fuera, ok := revisado(r, "fuera")
	if !ok || fuera.Blocked != "" {
		t.Fatalf("colaborador externo sin uso: %+v", fuera)
	}

	// Ni la dueña ni quien usó la organización se quitan desde aquí.
	claves := []string{lector.Key, fuera.Key, "cuenta:" + e.owner.ID.String(), "cuenta:" + e.maint.ID.String()}
	res, err := e.svc.RemoveUnused(ctx, dueno, e.org, 0, claves, false, nada)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(res, func(x accounts.ReviewResult) bool { return x.Done }) {
		t.Fatalf("sin confirmar no se toca nada: %+v", res)
	}
	res, err = e.svc.RemoveUnused(ctx, dueno, e.org, 0, claves, true, nada)
	if err != nil {
		t.Fatal(err)
	}
	for i, quiero := range []bool{true, true, false, false} {
		if res[i].Done != quiero {
			t.Errorf("%s: %+v", claves[i], res[i])
		}
	}
	r, err = e.svc.Review(ctx, dueno, e.org, 0, nada)
	if err != nil {
		t.Fatal(err)
	}
	for _, cuenta := range []string{"lector", "fuera"} {
		if _, ok := revisado(r, cuenta); ok {
			t.Errorf("%s sigue con acceso", cuenta)
		}
	}
	for _, quiero := range []string{audit.MemberRemoved, audit.OutsideRemoved, audit.AccessReviewApplied} {
		if !slices.Contains(e.auditActions(t), quiero+":ok") {
			t.Errorf("falta %s en la auditoría", quiero)
		}
	}
}

// Quien tiene un cargo se ve, se dice y no sale en una retirada en bloque.
func TestRevisionDeAccesosNoRetiraAQuienTieneCargo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dueno := e.caller(e.owner)
	nada := accounts.ReviewTools{}
	if err := e.svc.SetOrgDuty(ctx, dueno, e.org, "lector", authz.DutyBilling, true); err != nil {
		t.Fatal(err)
	}
	e.hace200dias(t)
	r, err := e.svc.Review(ctx, dueno, e.org, 0, nada)
	if err != nil {
		t.Fatal(err)
	}
	lector, ok := revisado(r, "lector")
	if !ok || lector.Blocked == "" || !strings.Contains(lector.Role, "cargo de facturación") {
		t.Fatalf("lector con cargo: %+v", lector)
	}
	res, err := e.svc.RemoveUnused(ctx, dueno, e.org, 0, []string{lector.Key}, true, nada)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Done {
		t.Errorf("se retiró a quien tiene cargo: %+v", res)
	}
}

func TestRevisionDeAccesosNoDejaTocarLoAjeno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	nada := accounts.ReviewTools{}
	otra := e.otraOrg(t)
	ajeno := e.nueva(t, "ajeno")
	if err := e.svc.AddMember(ctx, e.caller(e.admin), otra, ajeno.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(ajeno), otra, true); err != nil {
		t.Fatal(err)
	}
	e.hace200dias(t)
	clave := "cuenta:" + e.reader.ID.String()

	for _, c := range []accounts.Caller{e.caller(ajeno), e.caller(e.maint), e.caller(e.reader), e.caller(e.outsider), e.conToken(e.owner, authz.OrgRead, authz.OrgMembersManage)} {
		_, err := e.svc.Review(ctx, c, e.org, 0, nada)
		wantKind(t, err, accounts.KindForbidden, "revisión sin ser dueño o sin la marca")
		_, err = e.svc.RemoveUnused(ctx, c, e.org, 0, []string{clave}, true, nada)
		wantKind(t, err, accounts.KindForbidden, "retirar sin ser dueño o sin la marca")
		wantKind(t, e.svc.SetAccessReminder(ctx, c, e.org, false), accounts.KindForbidden, "apagar el recordatorio ajeno")
	}
	// Desde su organización, con la clave de otra, no se toca nada.
	res, err := e.svc.RemoveUnused(ctx, e.caller(ajeno), otra, 0, []string{clave}, true, nada)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Done || res[0].Name != "" {
		t.Errorf("la clave de otra organización: %+v", res)
	}
	r, err := e.svc.Review(ctx, e.caller(ajeno), otra, 0, nada)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range r.Accounts {
		if x.Account != "ajeno" && x.Account != "admin" {
			t.Errorf("sale lo ajeno: %+v", x)
		}
	}
	if _, err := e.svc.Review(ctx, e.conToken(e.owner, authz.OrgRead, authz.OrgAccessReview), e.org, 0, nada); err != nil {
		t.Error("marcado y de un dueño:", err)
	}
}

func TestRecordatorioDeRevisionDeAccesos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	toca := func() bool {
		t.Helper()
		due, err := e.svc.DueAccessReminders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(due, func(d accounts.AccessReminder) bool {
			return d.Org.ID == e.org.ID && slices.Contains(d.Owners, e.owner.ID) && d.Accounts > 0
		})
	}
	if toca() {
		t.Fatal("una organización recién creada no tiene nada que revisar")
	}
	e.hace200dias(t)
	if !toca() {
		t.Fatal("con accesos sin usar, toca")
	}
	if err := e.svc.AccessReminded(ctx, e.org.ID); err != nil {
		t.Fatal(err)
	}
	if toca() {
		t.Error("ya se avisó")
	}
	if _, err := e.pool.Exec(ctx, "UPDATE org_access_reviews SET reminded_at = now() - interval '200 days'"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetAccessReminder(ctx, e.caller(e.owner), e.org, false); err != nil {
		t.Fatal(err)
	}
	if toca() {
		t.Error("apagado no avisa")
	}
}
