package quota_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/quota"
	"jighub/internal/store"
)

type env struct {
	pool *pgxpool.Pool
	q    *store.Queries
	svc  *quota.Service
	org  store.Organization
}

func newEnv(t *testing.T, enforce bool, plan string) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	e := &env{pool: pool, q: q, svc: quota.New(pool, enforce)}
	var err error
	if e.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Provision(ctx, q, e.org.ID); err != nil {
		t.Fatal(err)
	}
	if plan != "" {
		e.setPlan(t, plan)
	}
	return e
}

func (e *env) setPlan(t *testing.T, plan string) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE org_subscriptions SET plan_key = $2 WHERE org_id = $1", e.org.ID, plan); err != nil {
		t.Fatal(err)
	}
}

func (e *env) user(t *testing.T, handle, kind string) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if kind == "agent" {
		if _, err := e.pool.Exec(ctx, "UPDATE users SET kind = 'agent', responsible_org_id = $2 WHERE id = $1", u.ID, e.org.ID); err != nil {
			t.Fatal(err)
		}
		u.Kind = "agent"
		u.ResponsibleOrgID = &e.org.ID
	}
	return u
}

func (e *env) member(t *testing.T, handle, kind string) store.User {
	t.Helper()
	u := e.user(t, handle, kind)
	if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) members(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		e.member(t, fmt.Sprintf("p%d", i), "person")
	}
}

func (e *env) projects(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.org.ID, Slug: fmt.Sprintf("pr%d", i), Name: "x", JigdProject: fmt.Sprintf("pr%d", i), Visibility: "private"}); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) check(r quota.Resource, n int) error {
	return e.svc.Check(context.Background(), e.q, e.org.ID, r, n)
}

func wantExceeded(t *testing.T, err error, r quota.Resource, limit, used int) *quota.Exceeded {
	t.Helper()
	var ex *quota.Exceeded
	if !errors.As(err, &ex) {
		t.Fatalf("se esperaba una cuota agotada de %s: %v", r, err)
	}
	if ex.Resource != r || ex.Limit != limit || ex.Used != used {
		t.Errorf("cuota agotada: %+v, se esperaba %s límite %d uso %d", ex, r, limit, used)
	}
	return ex
}

func TestSingleNoLimitaNada(t *testing.T) {
	e := newEnv(t, false, "")
	if got := e.svc.DefaultPlan(); got != "autoalojado" {
		t.Fatalf("plan por defecto de single: %s", got)
	}
	if sub, _ := e.q.GetOrgSubscription(context.Background(), e.org.ID); sub.PlanKey != "autoalojado" {
		t.Fatalf("la organización de single nace en autoalojado: %s", sub.PlanKey)
	}
	// Aunque la organización quedara en un plan con límites, con la cuota apagada nada se limita.
	e.setPlan(t, "gratis")
	e.members(t, 8)
	for _, r := range quota.All {
		if err := e.check(r, 1000); err != nil {
			t.Errorf("single no limita %s: %v", r, err)
		}
	}
	if err := e.svc.CheckJoin(context.Background(), e.q, e.org.ID); err != nil {
		t.Errorf("single no limita la entrada: %v", err)
	}
	if err := e.svc.CheckTokens(context.Background(), e.q, e.user(t, "equis", "person")); err != nil {
		t.Errorf("single no limita tokens: %v", err)
	}
	// El plan autoalojado es ilimitado en la base.
	e.setPlan(t, "autoalojado")
	sum, err := e.svc.Summarize(context.Background(), e.q, e.org.ID)
	if err != nil || sum.Enforced {
		t.Fatalf("resumen de single: %+v %v", sum, err)
	}
	for _, ln := range sum.Lines {
		if ln.Limit != nil || ln.Over {
			t.Errorf("autoalojado es ilimitado: %+v", ln)
		}
	}
}

func TestLimitesDelPlanGratis(t *testing.T) {
	e := newEnv(t, true, "")
	if got := e.svc.DefaultPlan(); got != "gratis" {
		t.Fatalf("plan por defecto de cloud: %s", got)
	}
	e.members(t, 4)
	if err := e.check(quota.Members, 1); err != nil {
		t.Fatalf("la quinta persona cabe: %v", err)
	}
	e.members(t, 0)
	e.member(t, "quinta", "person")
	err := e.check(quota.Members, 1)
	ex := wantExceeded(t, err, quota.Members, 5, 5)
	if ex.OrgSlug != "acme" || ex.BillingPath() != "/orgs/acme/facturacion" {
		t.Errorf("la cuota debe apuntar a Plan y facturación de acme: %+v", ex)
	}
	for _, want := range []string{"Gratis", "5", "Plan y facturación"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("el mensaje %q debe decir %q", err.Error(), want)
		}
	}
	if err := e.check(quota.Members, 0); err != nil {
		t.Errorf("sumar cero no se rechaza: %v", err)
	}
	// Los agentes y los proyectos cuentan aparte.
	e.member(t, "bot1", "agent")
	if err := e.check(quota.Agents, 1); err != nil {
		t.Errorf("un agente cabe aunque las personas estén llenas: %v", err)
	}
	e.projects(t, 10)
	wantExceeded(t, e.check(quota.Projects, 1), quota.Projects, 10, 10)
}

func TestIlimitadoYAlmacenamientoSinMedir(t *testing.T) {
	e := newEnv(t, true, "empresa") // proyectos ilimitados
	e.projects(t, 12)
	if err := e.check(quota.Projects, 500); err != nil {
		t.Errorf("ilimitado: %v", err)
	}
	wantExceeded(t, e.check(quota.Members, 251), quota.Members, 250, 0)
	// El almacenamiento va por bytes (ReserveStorage) y la auditoría es un tope de consulta: Check no los mira.
	if err := e.check(quota.StorageMB, 1<<30); err != nil {
		t.Errorf("Check no decide el almacenamiento: %v", err)
	}
	sum, _ := e.svc.Summarize(context.Background(), e.q, e.org.ID)
	for _, ln := range sum.Lines {
		if ln.Resource == quota.StorageMB && (ln.Used != 0 || ln.Limit == nil || *ln.Limit != 102400) {
			t.Errorf("almacenamiento de Empresa: %+v", ln)
		}
	}
}

func TestOverridesDelAdministrador(t *testing.T) {
	e := newEnv(t, true, "")
	ctx := context.Background()
	e.members(t, 5)
	wantExceeded(t, e.check(quota.Members, 1), quota.Members, 5, 5)

	set := func(v *int32) {
		if err := e.q.UpsertQuotaOverride(ctx, store.UpsertQuotaOverrideParams{OrgID: e.org.ID, Resource: "members", LimitValue: v, Note: "acuerdo"}); err != nil {
			t.Fatal(err)
		}
	}
	ten := int32(10)
	set(&ten)
	if err := e.check(quota.Members, 5); err != nil {
		t.Errorf("con el límite en 10 caben 5 más: %v", err)
	}
	wantExceeded(t, e.check(quota.Members, 6), quota.Members, 10, 5)
	set(nil) // ilimitado
	if err := e.check(quota.Members, 1000); err != nil {
		t.Errorf("límite manual ilimitado: %v", err)
	}
	two := int32(2)
	set(&two)
	ex := wantExceeded(t, e.check(quota.Members, 1), quota.Members, 2, 5)
	if !ex.Manual || !strings.Contains(ex.Error(), "administrador de la instalación") {
		t.Errorf("el mensaje debe decir que lo fijó el administrador: %v", ex)
	}
	if n, err := e.q.DeleteQuotaOverride(ctx, store.DeleteQuotaOverrideParams{OrgID: e.org.ID, Resource: "members"}); err != nil || n != 1 {
		t.Fatalf("quitar el límite manual: %d %v", n, err)
	}
	if ex := wantExceeded(t, e.check(quota.Members, 1), quota.Members, 5, 5); ex.Manual {
		t.Error("sin override vuelve a valer el plan")
	}
}

// Bajar a un plan con menos límite que el uso no borra nada: queda sobre la cuota y no deja crear más.
func TestSobreLaCuota(t *testing.T) {
	e := newEnv(t, true, "equipo")
	ctx := context.Background()
	e.projects(t, 12)
	if err := e.check(quota.Projects, 1); err != nil {
		t.Fatalf("en Equipo caben más proyectos: %v", err)
	}
	e.setPlan(t, "gratis") // 10 proyectos
	if n, _ := e.q.CountOrgProjects(ctx, e.org.ID); n != 12 {
		t.Fatalf("no se borra nada al bajar de plan: %d", n)
	}
	wantExceeded(t, e.check(quota.Projects, 1), quota.Projects, 10, 12)
	sum, err := e.svc.Summarize(ctx, e.q, e.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, ln := range sum.Lines {
		if ln.Resource == quota.Projects {
			found = true
			if !ln.Over || ln.Used != 12 {
				t.Errorf("proyectos debe figurar sobre la cuota: %+v", ln)
			}
		} else if ln.Over {
			t.Errorf("solo proyectos está sobre la cuota: %+v", ln)
		}
	}
	if !found {
		t.Fatal("falta la línea de proyectos")
	}
}

func TestInvitacionesPendientesReservanPlaza(t *testing.T) {
	e := newEnv(t, true, "")
	ctx := context.Background()
	e.members(t, 4)
	mk := func(h byte) store.OrgInvitation {
		inv, err := e.q.CreateInvitation(ctx, store.CreateInvitationParams{OrgID: e.org.ID, Role: "reader", TokenHash: []byte{h}, MaxUses: 1,
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}
	inv := mk(1)
	wantExceeded(t, e.check(quota.Members, 1), quota.Members, 5, 5) // 4 miembros + 1 pendiente
	if err := e.svc.CheckJoin(ctx, e.q, e.org.ID); err != nil {
		t.Errorf("quien acepta su propia invitación tiene plaza: %v", err)
	}
	if _, err := e.q.RevokeInvitation(ctx, store.RevokeInvitationParams{ID: inv.ID, OrgID: e.org.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.check(quota.Members, 1); err != nil {
		t.Errorf("una invitación revocada libera la plaza: %v", err)
	}
	e.member(t, "quinto", "person")
	wantExceeded(t, e.svc.CheckJoin(ctx, e.q, e.org.ID), quota.Members, 5, 5)
}

func TestTokensPorCuenta(t *testing.T) {
	e := newEnv(t, true, "")
	ctx := context.Background()
	ana := e.member(t, "ana", "person")
	mkTok := func(u store.User, i int) {
		if _, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: u.ID, Name: "t", Prefix: "jh_pat_abcd", TokenHash: []byte(fmt.Sprintf("%s-%d", u.Handle, i)),
			Permissions: []string{"org.read"}, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		mkTok(ana, i)
	}
	if err := e.svc.CheckTokens(ctx, e.q, ana); err != nil {
		t.Fatalf("el quinto token cabe: %v", err)
	}
	mkTok(ana, 4)
	ex := wantExceeded(t, e.svc.CheckTokens(ctx, e.q, ana), quota.TokensPerUser, 5, 5)
	if ex.Subject != "@ana" || !strings.Contains(ex.Error(), "@ana") {
		t.Errorf("debe decir de qué cuenta habla: %v", ex)
	}
	// Los revocados y los vencidos no cuentan.
	if _, err := e.pool.Exec(ctx, "UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND token_hash = $2", ana.ID, []byte("ana-0")); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CheckTokens(ctx, e.q, ana); err != nil {
		t.Errorf("un token revocado libera cupo: %v", err)
	}
	// Un agente de la organización usa el límite de la organización; el de otra cuenta no se mezcla.
	bot := e.member(t, "bot", "agent")
	if err := e.svc.CheckTokens(ctx, e.q, bot); err != nil {
		t.Errorf("el agente empieza sin tokens: %v", err)
	}
	// Quien no es de ninguna organización cae en el límite del plan inicial.
	loner := e.user(t, "solo", "person")
	for i := 0; i < 5; i++ {
		mkTok(loner, i)
	}
	wantExceeded(t, e.svc.CheckTokens(ctx, e.q, loner), quota.TokensPerUser, 5, 5)
	// En un plan con más cupo, el límite más generoso de sus organizaciones manda.
	e.setPlan(t, "equipo")
	if err := e.svc.CheckTokens(ctx, e.q, ana); err != nil {
		t.Errorf("en Equipo caben 20 tokens: %v", err)
	}
}

// Dos altas a la vez no pueden pasar las dos por el último cupo: la comprobación bloquea la organización.
func TestComprobacionConcurrenteNoSobrepasa(t *testing.T) {
	e := newEnv(t, true, "")
	ctx := context.Background()
	e.projects(t, 9) // Gratis: 10
	results := make(chan error, 6)
	for i := 0; i < 6; i++ {
		go func() {
			tx, err := e.pool.Begin(ctx)
			if err != nil {
				results <- err
				return
			}
			defer tx.Rollback(ctx)
			q := store.New(tx)
			if err := e.svc.Check(ctx, q, e.org.ID, quota.Projects, 1); err != nil {
				results <- err
				return
			}
			_, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "c" + uuid.NewString()[:6], Name: "c", JigdProject: "c" + uuid.NewString()[:6], Visibility: "private"})
			if err == nil {
				err = tx.Commit(ctx)
			}
			results <- err
		}()
	}
	ok, rejected := 0, 0
	for i := 0; i < 6; i++ {
		err := <-results
		var ex *quota.Exceeded
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ex):
			rejected++
		default:
			t.Fatal(err)
		}
	}
	if n, _ := e.q.CountOrgProjects(ctx, e.org.ID); ok != 1 || rejected != 5 || n != 10 {
		t.Errorf("entraron %d, rechazados %d, proyectos %d: debía entrar exactamente uno", ok, rejected, n)
	}
}
