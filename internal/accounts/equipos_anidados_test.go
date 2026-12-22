package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func (e *env) team(t *testing.T, org store.Organization, slug string) store.Team {
	t.Helper()
	team, err := e.svc.CreateTeam(context.Background(), e.caller(e.admin), org, slug, slug, "")
	if err != nil {
		t.Fatal(err)
	}
	return team
}

func (e *env) privado(t *testing.T, slug string) store.Project {
	t.Helper()
	p, err := e.svc.CreateProject(context.Background(), e.alta(e.owner), e.org, slug, slug, "", slug, authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) under(t *testing.T, c store.User, child, parent store.Team) error {
	t.Helper()
	return e.svc.SetTeamParent(context.Background(), e.caller(c), e.org, child.ID, &parent.ID)
}

func (e *env) roleOn(t *testing.T, u store.User, p store.Project) authz.Role {
	t.Helper()
	r, err := authz.New(e.q).ProjectRole(context.Background(), authz.ActorOf(u), authz.ProjectRes(p))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (e *env) sees(t *testing.T, u store.User, p store.Project) bool {
	t.Helper()
	list, err := authz.New(e.q).VisibleProjects(context.Background(), authz.ActorOf(u))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.ID == p.ID {
			return true
		}
	}
	return false
}

// El hijo hereda del padre y del abuelo; nunca al revés. Quitar el padre o borrarlo quita lo heredado.
func TestEquipoHeredaDelPadre(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	arriba, abajo := e.privado(t, "de-arriba"), e.privado(t, "de-abajo")
	abuelo, padre, hijo := e.team(t, e.org, "abuelo"), e.team(t, e.org, "padre"), e.team(t, e.org, "hijo")
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), arriba, abuelo.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), abajo, hijo.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, hijo.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, abuelo.ID, e.maint.Handle); err != nil {
		t.Fatal(err)
	}
	if got := e.roleOn(t, e.reader, arriba); got != authz.RoleNone {
		t.Fatalf("antes de colgar no hay herencia: %q", got)
	}
	if err := e.under(t, e.owner, padre, abuelo); err != nil {
		t.Fatal(err)
	}
	if err := e.under(t, e.owner, hijo, padre); err != nil {
		t.Fatal(err)
	}
	if got := e.roleOn(t, e.reader, arriba); got != authz.RoleContributor || !e.sees(t, e.reader, arriba) {
		t.Fatalf("el nieto hereda del abuelo: %q", got)
	}
	if got := e.roleOn(t, e.maint, abajo); got != authz.RoleNone || e.sees(t, e.maint, abajo) {
		t.Fatalf("el abuelo no recibe lo del nieto: %q", got)
	}
	reach, err := e.q.ListTeamReachMembers(ctx, abuelo.ID)
	if err != nil || len(reach) != 2 {
		t.Fatalf("al abuelo llegan los suyos y los del nieto: %v %v", reach, err)
	}
	access, err := e.q.ListTeamAccess(ctx, hijo.ID)
	if err != nil || len(access) != 2 {
		t.Fatalf("accesos del nieto: %v %v", access, err)
	}

	// Quitar el enlace de en medio corta la herencia.
	if err := e.svc.SetTeamParent(ctx, e.caller(e.owner), e.org, padre.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.roleOn(t, e.reader, arriba); got != authz.RoleNone || e.sees(t, e.reader, arriba) {
		t.Fatalf("sin enlace no queda acceso: %q", got)
	}

	// Borrar el padre deja al hijo sin padre.
	if err := e.under(t, e.owner, padre, abuelo); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteTeam(ctx, e.caller(e.owner), e.org, padre.ID); err != nil {
		t.Fatal(err)
	}
	after, err := e.q.GetTeam(ctx, hijo.ID)
	if err != nil || after.ParentTeamID != nil {
		t.Fatalf("el hijo sigue, sin padre: %v %v", after.ParentTeamID, err)
	}
	if got := e.roleOn(t, e.reader, arriba); got != authz.RoleNone {
		t.Fatalf("borrado el padre no queda lo heredado: %q", got)
	}
	if got := e.roleOn(t, e.reader, abajo); got != authz.RoleContributor {
		t.Fatalf("lo propio se conserva: %q", got)
	}
	if !contains(e.auditActions(t), "team.parent.set:ok") {
		t.Error("el cambio de padre no quedó en la auditoría")
	}
}

func TestEquipoPadreSinCiclosNiMasDeCincoNiveles(t *testing.T) {
	e := newEnv(t)
	var chain []store.Team
	for _, slug := range []string{"n1", "n2", "n3", "n4", "n5", "n6", "n7"} {
		chain = append(chain, e.team(t, e.org, slug))
	}
	wantKind(t, e.under(t, e.owner, chain[0], chain[0]), accounts.KindInvalid, "de sí mismo")
	for i := 1; i < accounts.MaxTeamDepth; i++ {
		if err := e.under(t, e.owner, chain[i], chain[i-1]); err != nil {
			t.Fatalf("nivel %d: %v", i+1, err)
		}
	}
	wantKind(t, e.under(t, e.owner, chain[0], chain[2]), accounts.KindInvalid, "ciclo")
	wantKind(t, e.under(t, e.owner, chain[5], chain[4]), accounts.KindInvalid, "sexto nivel")
	// Mover una rama entera también cuenta lo que cuelga de ella.
	if err := e.under(t, e.owner, chain[6], chain[5]); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.under(t, e.owner, chain[5], chain[3]), accounts.KindInvalid, "rama que no cabe")
	if err := e.under(t, e.owner, chain[5], chain[2]); err != nil {
		t.Fatalf("la rama cabe justo: %v", err)
	}
}

// Administrar equipos no basta para heredar, ni dar, lo que no se tiene.
func TestEquipoPadreNoDaMasDeLoQueSeTiene(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.privado(t, "secreto")
	nucleo, medio, mios := e.team(t, e.org, "nucleo"), e.team(t, e.org, "medio"), e.team(t, e.org, "mios")
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), p, nucleo.ID, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, mios.ID, e.maint.Handle); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.under(t, e.maint, mios, nucleo), accounts.KindForbidden, "colgar su equipo de uno por encima")
	if got := e.roleOn(t, e.maint, p); got != authz.RoleNone {
		t.Fatalf("no debía heredar: %q", got)
	}
	// Tampoco por un padre que a su vez lo hereda.
	if err := e.under(t, e.owner, medio, nucleo); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.under(t, e.maint, mios, medio), accounts.KindForbidden, "padre que hereda")
	// Ni sumándose a un equipo que hereda.
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, medio.ID, e.maint.Handle), accounts.KindForbidden, "sumarse a quien hereda")
	// Con el rol, sí.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.maint.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.under(t, e.maint, mios, medio); err != nil {
		t.Fatalf("con el rol del padre puede: %v", err)
	}
	// Un lector de la organización no administra equipos.
	wantKind(t, e.svc.SetTeamParent(ctx, e.caller(e.reader), e.org, mios.ID, nil), accounts.KindForbidden, "lector")
}

func TestEquipoPadreSoloDeSuOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	mio, ajeno := e.team(t, e.org, "mio"), e.team(t, otra, "ajeno")
	wantKind(t, e.under(t, e.admin, mio, ajeno), accounts.KindNotFound, "padre de otra organización")
	wantKind(t, e.under(t, e.admin, ajeno, mio), accounts.KindNotFound, "hijo de otra organización")
	// La base tampoco lo admite, escriba quien escriba.
	if err := e.q.SetTeamParent(ctx, store.SetTeamParentParams{Parent: &ajeno.ID, ID: mio.ID, OrgID: e.org.ID}); err == nil {
		t.Fatal("la base admitió un padre de otra organización")
	}

	// Las vistas obedecen a la seguridad por filas.
	padre := e.team(t, e.org, "padre")
	if err := e.under(t, e.admin, mio, padre); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.admin), e.org, mio.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	app := dbtest.CloudPool(t, e.pool)
	for _, view := range []string{"team_lineage", "team_reach"} {
		var propias, ajenas int
		if err := app.QueryRow(rls.WithOrg(ctx, e.org.ID), "SELECT count(*) FROM "+view+" WHERE org_id = $1", e.org.ID).Scan(&propias); err != nil || propias == 0 {
			t.Errorf("%s desde su organización: %d, %v", view, propias, err)
		}
		if err := app.QueryRow(rls.WithOrg(ctx, uuid.New()), "SELECT count(*) FROM "+view).Scan(&ajenas); err != nil || ajenas != 0 {
			t.Errorf("%s desde otra organización: %d, %v", view, ajenas, err)
		}
	}
}

// Lo que llena el proveedor de identidad no lo aprueba nadie uno a uno: colgarlo de otro, él o un subequipo, pide dueño.
func TestEquipoDelProveedorColgarloPideDueno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Proveedor"), SetMembers: &[]uuid.UUID{e.reader.ID}})
	if err != nil {
		t.Fatal(err)
	}
	fed, err := e.q.GetTeam(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	medio, arriba := e.team(t, e.org, "medio"), e.team(t, e.org, "arriba")
	wantKind(t, e.under(t, e.maint, fed, arriba), accounts.KindForbidden, "un mantenedor no cuelga un equipo del proveedor")
	if err := e.under(t, e.owner, fed, medio); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.under(t, e.maint, medio, arriba), accounts.KindForbidden, "ni uno que lo tiene de subequipo")
	if err := e.under(t, e.owner, medio, arriba); err != nil {
		t.Fatal(err)
	}
	rows, err := e.q.ListProviderFedTeams(ctx, arriba.ID)
	if err != nil || len(rows) != 1 || rows[0].ID != fed.ID {
		t.Fatalf("debajo de arriba llena el proveedor: %v %v", rows, err)
	}
	if err := e.svc.SetTeamParent(ctx, e.caller(e.maint), e.org, medio.ID, nil); err != nil {
		t.Fatalf("quitar el padre sigue igual: %v", err)
	}
}

// SCIM no conecta ni llena un equipo que ya cuelga de otro hasta que un dueño lo permite.
func TestEquipoConPadreElProveedorEsperaAlDueno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	proyecto := e.privado(t, "de-arriba")
	arriba, hijo := e.team(t, e.org, "arriba"), e.team(t, e.org, "hijo")
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), proyecto, arriba.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.under(t, e.owner, hijo, arriba); err != nil {
		t.Fatal(err)
	}
	add := accounts.ScimGroupInput{Add: []uuid.UUID{e.reader.ID}}
	_, err := e.svc.ScimUpdateGroup(ctx, p, hijo.ID, add)
	wantKind(t, err, accounts.KindForbidden, "meter gente sin enlazar")
	_, err = e.svc.ScimUpdateGroup(ctx, p, hijo.ID, accounts.ScimGroupInput{ExternalID: ptr("ext-hijo")})
	wantKind(t, err, accounts.KindForbidden, "enlazar")
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE org_id = $1 AND action = $2 AND result = 'denied'", e.org.ID, audit.ScimGroupReject); n != 2 {
		t.Fatalf("los dos rechazos quedan como denegados: %d", n)
	}
	if got := e.roleOn(t, e.reader, proyecto); got != authz.RoleNone {
		t.Fatalf("rechazado no hereda nada: %q", got)
	}
	wantKind(t, e.svc.AllowProviderFill(ctx, e.caller(e.maint), e.org, hijo.ID), accounts.KindForbidden, "permitirlo es de dueños")
	if err := e.svc.AllowProviderFill(ctx, e.caller(e.owner), e.org, hijo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimUpdateGroup(ctx, p, hijo.ID, add); err != nil {
		t.Fatalf("permitido, el proveedor lo llena: %v", err)
	}
	if got := e.roleOn(t, e.reader, proyecto); got != authz.RoleContributor {
		t.Fatalf("y quien entra hereda: %q", got)
	}
}

// Meter gente sin externalId también conecta el equipo.
func TestEquipoLlenadoSinEnlaceCuentaComoDelProveedor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	hijo, arriba := e.team(t, e.org, "hijo"), e.team(t, e.org, "arriba")
	if _, err := e.svc.ScimUpdateGroup(ctx, p, hijo.ID, accounts.ScimGroupInput{Add: []uuid.UUID{e.reader.ID}}); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.under(t, e.maint, hijo, arriba), accounts.KindForbidden, "colgar lo que el proveedor llenó")
}
