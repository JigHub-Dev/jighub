package accounts_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func filaDe(rep accounts.AccessReport, cuenta, proyecto string) (accounts.AccessRow, bool) {
	i := slices.IndexFunc(rep.Rows, func(r accounts.AccessRow) bool { return r.Account == cuenta && r.Project == proyecto })
	if i < 0 {
		return accounts.AccessRow{}, false
	}
	return rep.Rows[i], true
}

func textos(r accounts.AccessRow) string {
	var out []string
	for _, s := range r.Sources {
		out = append(out, s.Text())
	}
	return strings.Join(out, " | ")
}

func TestQuienPuedeQueDiceDeDondeViene(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dueno := e.caller(e.owner)
	padre, hijo := e.team(t, e.org, "plataforma"), e.team(t, e.org, "movil")
	if err := e.under(t, e.admin, hijo, padre); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, dueno, e.org, hijo.ID, "lector"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectTeamRole(ctx, dueno, e.proj, padre.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRoleUntil(ctx, dueno, e.proj, "fuera", authz.RoleReader, enUnMes()); err != nil {
		t.Fatal(err)
	}

	rep, err := e.svc.OrgAccessReport(ctx, dueno, e.org, accounts.ReportFilter{Project: "web"})
	if err != nil {
		t.Fatal(err)
	}
	lector, ok := filaDe(rep, "lector", "web")
	if !ok || lector.Role != string(authz.RoleContributor) || !strings.Contains(textos(lector), "heredado de su equipo padre plataforma") {
		t.Errorf("lector por equipo padre: %+v (%s)", lector, textos(lector))
	}
	fuera, ok := filaDe(rep, "fuera", "web")
	if !ok || fuera.Role != string(authz.RoleReader) || len(fuera.Sources) != 1 || fuera.Sources[0].ExpiresAt == nil {
		t.Errorf("acceso temporal: %+v", fuera)
	}
	admin, ok := filaDe(rep, "admin", "web")
	if !ok || admin.Role != string(authz.RoleOwner) || !strings.Contains(textos(admin), "Administra la instalación") {
		t.Errorf("la administración de la instalación: %+v", admin)
	}
	// El proyecto es privado: ser miembro de la organización no basta.
	if mante, ok := filaDe(rep, "mante", "web"); !ok || strings.Contains(textos(mante), "de la organización") {
		t.Errorf("la mantenedora entra por su rol de proyecto: %+v", mante)
	}

	// Lo que dice el informe es lo que dice authz.
	all, err := e.svc.OrgAccessReport(ctx, dueno, e.org, accounts.ReportFilter{})
	if err != nil {
		t.Fatal(err)
	}
	az := authz.New(e.q)
	for _, r := range all.Rows {
		if r.Project != "web" {
			continue
		}
		u, err := e.q.GetUserByHandle(ctx, r.Account)
		if err != nil {
			t.Fatal(err)
		}
		if got := az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(e.proj)); got != (r.Role != "") {
			t.Errorf("%s: el informe dice %q y authz %v", r.Account, r.Role, got)
		}
	}
	if len(all.Pending) != 0 {
		t.Errorf("no hay nada pendiente: %+v", all.Pending)
	}

	var csv strings.Builder
	if err := all.WriteCSV(&csv); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(csv.String(), "seccion,cuenta,") || !strings.Contains(csv.String(), "plataforma") {
		t.Errorf("CSV:\n%s", csv.String())
	}
}

// Los cargos salen con lo que suman, y a un agente se le enseña el rol con el tope de la organización puesto.
func TestQuienPuedeQueCuentaCargosYElTopeDeAgentes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetOrgDuty(ctx, e.caller(e.owner), e.org, e.reader.Handle, authz.DutySecurity, true); err != nil {
		t.Fatal(err)
	}
	bot := e.agenteDe(t, "bot-con-tope", e.owner)
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO org_agent_ceiling (org_id, max_role) VALUES ($1, 'reader')", e.org.ID); err != nil {
		t.Fatal(err)
	}
	rep, err := e.svc.OrgAccessReport(ctx, e.caller(e.owner), e.org, accounts.ReportFilter{})
	if err != nil {
		t.Fatal(err)
	}
	lector, ok := filaDe(rep, e.reader.Handle, "")
	if !ok || !strings.Contains(strings.Join(lector.Notes, " "), "Cargo de seguridad") {
		t.Errorf("el cargo no sale: %+v", lector)
	}
	fila, ok := filaDe(rep, "bot-con-tope", "")
	if !ok || fila.Role != string(authz.RoleReader) || !strings.Contains(strings.Join(fila.Notes, " "), "limita a sus agentes") {
		t.Errorf("el tope no sale: %+v", fila)
	}
}

func TestQuienPuedeQueNoEnsenaLoAjeno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra := e.otraOrg(t)
	ajeno := e.nueva(t, "ajeno")
	if err := e.svc.AddMember(ctx, e.caller(e.admin), otra, ajeno.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(ajeno), otra, true); err != nil {
		t.Fatal(err)
	}

	for _, c := range []accounts.Caller{e.caller(e.outsider), e.caller(e.reader), e.caller(e.maint), e.caller(ajeno)} {
		_, err := e.svc.OrgAccessReport(ctx, c, e.org, accounts.ReportFilter{})
		wantKind(t, err, accounts.KindForbidden, "informe de una organización ajena o sin ser dueño")
	}
	for _, c := range []accounts.Caller{e.caller(e.outsider), e.caller(e.reader), e.caller(ajeno)} {
		_, err := e.svc.ProjectAccessReport(ctx, c, e.org, e.proj)
		wantKind(t, err, accounts.KindForbidden, "informe de un proyecto sin administrarlo")
	}
	if _, err := e.svc.ProjectAccessReport(ctx, e.caller(e.maint), e.org, e.proj); err != nil {
		t.Fatal("la dueña del proyecto ve el suyo:", err)
	}

	// El dueño de otra organización ve la suya, y en ella no hay nada de esta.
	rep, err := e.svc.OrgAccessReport(ctx, e.caller(ajeno), otra, accounts.ReportFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Rows {
		if r.Org != "otra" || r.Account == "mante" || r.Account == "lector" || r.Account == "dueno" {
			t.Errorf("sale lo ajeno: %+v", r)
		}
	}
	_, err = e.svc.OrgAccessReport(ctx, e.caller(ajeno), otra, accounts.ReportFilter{Account: "mante"})
	wantKind(t, err, accounts.KindNotFound, "filtrar por una cuenta que no tiene nada aquí")
	_, err = e.svc.OrgAccessReport(ctx, e.caller(ajeno), otra, accounts.ReportFilter{Project: "web"})
	wantKind(t, err, accounts.KindNotFound, "filtrar por un proyecto de otra organización")

	// Lo propio: solo lo suyo, y lo de otra cuenta no se pide.
	mio, err := e.svc.MyAccess(ctx, e.caller(e.reader), e.reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range mio.Rows {
		if r.Account != "lector" {
			t.Errorf("en lo propio sale otra cuenta: %+v", r)
		}
	}
	if len(mio.Rows) != 1 || len(mio.Pending) != 0 || len(mio.Credentials) != 0 {
		t.Errorf("lo del lector es su pertenencia: %+v", mio)
	}
	nada, err := e.svc.MyAccess(ctx, e.caller(e.outsider), e.outsider)
	if err != nil || len(nada.Rows) != 0 {
		t.Errorf("quien no tiene nada no ve nada: %v %+v", err, nada)
	}
	_, err = e.svc.MyAccess(ctx, e.caller(e.reader), e.owner)
	wantKind(t, err, accounts.KindNotFound, "lo de otra persona")
	bot := e.agenteDe(t, "bot-de-mante", e.maint)
	_, err = e.svc.MyAccess(ctx, e.caller(e.reader), bot)
	wantKind(t, err, accounts.KindNotFound, "el agente de otra persona")
	if _, err := e.svc.MyAccess(ctx, e.caller(e.maint), bot); err != nil {
		t.Error("su responsable lo ve:", err)
	}
}

func TestElPermisoDeInformeDeUnToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.svc.OrgAccessReport(ctx, e.conToken(e.owner, authz.OrgRead), e.org, accounts.ReportFilter{})
	wantKind(t, err, accounts.KindForbidden, "token sin org.access.read")
	if _, err := e.svc.OrgAccessReport(ctx, e.conToken(e.owner, authz.OrgRead, authz.OrgAccessReport), e.org, accounts.ReportFilter{}); err != nil {
		t.Error("marcado y de un dueño:", err)
	}
	_, err = e.svc.OrgAccessReport(ctx, e.conToken(e.reader, authz.OrgRead, authz.OrgAccessReport), e.org, accounts.ReportFilter{})
	wantKind(t, err, accounts.KindForbidden, "marcado no da lo que la persona no tiene")
}
