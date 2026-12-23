package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// cloud enciende las cuotas: la organización de la prueba usa el plan Gratis (5 personas, 10 proyectos, 3 agentes).
func (e *env) cloud(t *testing.T) {
	t.Helper()
	e.svc.Quota = quota.New(e.pool, true)
	if err := e.svc.Quota.Provision(context.Background(), e.q, e.org.ID); err != nil {
		t.Fatal(err)
	}
}

func (e *env) newUser(t *testing.T, h string) store.User {
	t.Helper()
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: h, DisplayName: h})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// wantQuota comprueba la clase del error, el mensaje y que la rechazada quedó en la auditoría con su detalle.
func (e *env) wantQuota(t *testing.T, err error, resource string, what string) {
	t.Helper()
	wantKind(t, err, accounts.KindQuota, what)
	if err == nil {
		return
	}
	if accounts.HTTPStatus(err) != 402 {
		t.Errorf("%s: una cuota agotada es HTTP 402", what)
	}
	for _, want := range []string{"Gratis", "Plan y facturación"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: el mensaje %q debe decir %q", what, err.Error(), want)
		}
	}
	var ae *accounts.Error
	if !errors.As(err, &ae) || ae.Quota == nil || string(ae.Quota.Resource) != resource || ae.Quota.BillingPath() != "/orgs/acme/facturacion" {
		t.Errorf("%s: falta la cuota en el error: %+v", what, ae)
	}
	rows, qerr := e.q.ListAuditForOrg(context.Background(), store.ListAuditForOrgParams{OrgID: &e.org.ID, ID: 1 << 62, Limit: 200})
	if qerr != nil {
		t.Fatal(qerr)
	}
	for _, r := range rows {
		if r.Action == "quota.exceeded" && r.Result == "denied" && strings.Contains(string(r.Detail), `"recurso": "`+resource+`"`) {
			return
		}
	}
	t.Errorf("%s: la auditoría debe registrar el rechazo por cuota de %s", what, resource)
}

func TestCuotaDeMiembros(t *testing.T) {
	e := newEnv(t) // 4 personas: admin, dueño, mantenedor y lector
	e.cloud(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, "fuera", authz.RoleReader); err != nil {
		t.Fatalf("la quinta persona cabe: %v", err)
	}
	extra := e.newUser(t, "sexto")
	err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, extra.Handle, authz.RoleReader)
	e.wantQuota(t, err, "members", "sumar a la sexta persona")
	if _, err := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: e.org.ID, UserID: extra.ID}); err == nil {
		t.Error("el rechazado no debe quedar como miembro")
	}
	_, _, err = e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "")
	e.wantQuota(t, err, "members", "invitar con el cupo lleno")
	// Un agente no gasta plaza de persona.
	if _, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: "bot-1", Org: &e.org}); err != nil {
		t.Errorf("un agente no cuenta como persona: %v", err)
	}
}

func TestCuotaDeInvitaciones(t *testing.T) {
	e := newEnv(t)
	e.cloud(t)
	ctx := context.Background()
	tok, inv, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "para fuera")
	if err != nil {
		t.Fatalf("4 personas + 1 invitación = 5: %v", err)
	}
	// La invitación pendiente ya reservó la última plaza.
	_, _, err = e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "")
	e.wantQuota(t, err, "members", "segunda invitación con la plaza reservada")
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, "fuera", authz.RoleReader), accounts.KindQuota, "añadir a mano con la plaza reservada")
	// Si el cupo baja mientras la invitación está pendiente (el administrador lo fija a 4), aceptar ya no cabe: no se suma a nadie
	// y la invitación sigue ahí, para cuando el cupo vuelva a alcanzar.
	four := int32(4)
	if err := e.q.UpsertQuotaOverride(ctx, store.UpsertQuotaOverrideParams{OrgID: e.org.ID, Resource: "members", LimitValue: &four}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(e.outsider), tok)
	wantKind(t, err, accounts.KindQuota, "aceptar con el cupo ya bajado")
	if _, lerr := e.svc.LookupInvitation(ctx, tok, uuid.Nil); lerr != nil {
		t.Errorf("la invitación debe seguir pendiente: %v", lerr)
	}
	if _, rerr := e.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: e.org.ID, UserID: e.outsider.ID}); rerr == nil {
		t.Error("el que no cupo no debe quedar como miembro")
	}
	if _, err := e.q.DeleteQuotaOverride(ctx, store.DeleteQuotaOverrideParams{OrgID: e.org.ID, Resource: "members"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.outsider), tok); err != nil {
		t.Fatalf("aceptar la invitación reservada: %v", err)
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(e.outsider), "jh_inv_no-existe")
	wantKind(t, err, accounts.KindNotFound, "una invitación que no existe")
	_ = inv
}

func TestCuotaDeProyectos(t *testing.T) {
	e := newEnv(t) // un proyecto
	e.cloud(t)
	ctx := context.Background()
	for i := 2; i <= 10; i++ {
		slug := fmt.Sprintf("n%d", i)
		if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, slug, slug, "", slug, authz.VisPrivate); err != nil {
			t.Fatalf("%s cabe: %v", slug, err)
		}
	}
	_, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "once", "once", "", "once", authz.VisPrivate)
	e.wantQuota(t, err, "projects", "undécimo proyecto")
	// En Empresa los proyectos son ilimitados.
	if _, err := e.pool.Exec(ctx, "UPDATE org_subscriptions SET plan_key = 'empresa' WHERE org_id = $1", e.org.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		slug := fmt.Sprintf("p%d", i)
		if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, slug, slug, "", slug, authz.VisPrivate); err != nil {
			t.Fatalf("Empresa no limita proyectos: %v", err)
		}
	}
}

func TestCuotaDeAgentes(t *testing.T) {
	e := newEnv(t)
	e.cloud(t)
	ctx := context.Background()
	for _, h := range []string{"bot-a", "bot-b", "bot-c"} {
		if _, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: h, Org: &e.org}); err != nil {
			t.Fatalf("%s cabe: %v", h, err)
		}
	}
	_, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: "bot-d", Org: &e.org})
	e.wantQuota(t, err, "agents", "cuarto agente")
	if _, err := e.q.GetUserByHandle(ctx, "bot-d"); err == nil {
		t.Error("el agente rechazado no debe existir")
	}
	// Un agente propio de una persona no es de la organización: no cuenta.
	if _, err := e.svc.CreateAgent(ctx, e.caller(e.owner), accounts.AgentInput{Handle: "bot-mio"}); err != nil {
		t.Errorf("los agentes propios no cuentan en la organización: %v", err)
	}
}

func TestCuotaSoloEnCloud(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.Quota = quota.New(e.pool, false) // single
	for i := 0; i < 8; i++ {
		slug := fmt.Sprintf("p%d", i)
		if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, slug, slug, "", slug, authz.VisPrivate); err != nil {
			t.Fatalf("single no limita proyectos: %v", err)
		}
		if _, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: fmt.Sprintf("bot-%d", i), Org: &e.org}); err != nil {
			t.Fatalf("single no limita agentes: %v", err)
		}
	}
	// Y una organización nueva nace en autoalojado; en cloud, en gratis.
	o, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "nueva", "Nueva", false)
	if err != nil {
		t.Fatal(err)
	}
	if sub, _ := e.q.GetOrgSubscription(ctx, o.ID); sub.PlanKey != "autoalojado" {
		t.Errorf("en single nace en autoalojado: %s", sub.PlanKey)
	}
	e.svc.Quota = quota.New(e.pool, true)
	o2, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "nube", "Nube", false)
	if err != nil {
		t.Fatal(err)
	}
	if sub, _ := e.q.GetOrgSubscription(ctx, o2.ID); sub.PlanKey != "gratis" || sub.Status != "activa" {
		t.Errorf("en cloud nace en gratis: %+v", sub)
	}
}

// Cuatro proyectos a la vez con un solo cupo: entra exactamente uno.
func TestCuotaConcurrente(t *testing.T) {
	e := newEnv(t)
	e.cloud(t)
	ctx := context.Background()
	for i := 2; i <= 9; i++ {
		slug := fmt.Sprintf("n%d", i)
		if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, slug, slug, "", slug, authz.VisPrivate); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slug := fmt.Sprintf("c%d", i)
			_, errs[i] = e.svc.CreateProject(ctx, e.alta(e.maint), e.org, slug, slug, "", slug, authz.VisPrivate)
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case accounts.KindOf(err) != accounts.KindQuota:
			t.Errorf("error inesperado: %v", err)
		}
	}
	if n, _ := e.q.CountOrgProjects(ctx, e.org.ID); ok != 1 || n != 10 {
		t.Errorf("entraron %d y hay %d proyectos: debía entrar uno y quedar 10", ok, n)
	}
}
