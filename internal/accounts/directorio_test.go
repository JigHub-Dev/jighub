package accounts_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// A quien puso el directorio no lo quita la web; a quien se sumó a mano, sí, hasta que el directorio también lo nombra.
func TestEnUnEquipoSincronizadoMandaElDirectorio(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p := e.scimCorriente(t)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma"), SetMembers: &[]uuid.UUID{e.reader.ID}})
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inTeam := func(u store.User) int {
		return e.count(t, "SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2", g.ID, u.ID)
	}
	remove := func(u store.User) error { return e.svc.RemoveTeamMember(ctx, e.caller(e.owner), e.org, g.ID, u.ID) }

	if err := remove(e.reader); !errors.Is(err, accounts.ErrDirectoryMember) || inTeam(e.reader) != 1 {
		t.Fatalf("quien puso el directorio: %v, en el equipo %d", err, inTeam(e.reader))
	}

	add := func() {
		must(e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, g.ID, e.maint.Handle))
	}
	add()
	must(remove(e.maint))
	if inTeam(e.maint) != 0 {
		t.Fatal("la web no quitó a quien se sumó a mano")
	}
	add()
	_, err = e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{e.maint.ID}})
	must(err)
	if err := remove(e.maint); !errors.Is(err, accounts.ErrDirectoryMember) {
		t.Fatalf("puesta a mano y nombrada después por el directorio: %v", err)
	}
	// El directorio sí la quita.
	_, err = e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Remove: []uuid.UUID{e.maint.ID}})
	must(err)
	if inTeam(e.maint) != 0 {
		t.Fatal("el directorio no pudo quitar")
	}
}

// El veto saca de la organización y del equipo, y mientras dure no vuelve: ni por el directorio ni a mano.
func TestElVetoCortaYaYDura(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Con correo de un dominio verificado, para que el directorio pueda volver a sumarla después.
	must(e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: e.reader.ID, Email: ptr("lector@acme.test")}))
	// El directorio la conoce: puede seguir mandando cambios de ella después del veto.
	_, err := e.svc.ScimUpdateUser(ctx, p, e.reader.ID, accounts.ScimUserInput{ExternalID: ptr("00u-lector")})
	must(err)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma"), SetMembers: &[]uuid.UUID{e.reader.ID}})
	must(err)

	if err := e.svc.VetoMember(ctx, e.caller(e.maint), e.org, e.reader.ID, "salió"); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("solo una dueña veta: %v", err)
	}
	if err := e.svc.VetoMember(ctx, e.caller(e.owner), e.org, e.reader.ID, "  "); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("sin motivo: %v", err)
	}
	must(e.svc.VetoMember(ctx, e.caller(e.owner), e.org, e.reader.ID, "salió de la empresa"))
	out := func() {
		t.Helper()
		if role := e.memberRole(t, e.org, e.reader.ID); role != "" {
			t.Fatalf("sigue en la organización: %q", role)
		}
		if n := e.count(t, "SELECT count(*) FROM team_members WHERE user_id = $1", e.reader.ID); n != 0 {
			t.Fatalf("sigue en %d equipos", n)
		}
	}
	out()

	if _, err := e.svc.ScimUpdateUser(ctx, p, e.reader.ID, accounts.ScimUserInput{Active: ptr(true)}); !errors.Is(err, accounts.ErrOrgVetoed) {
		t.Fatalf("activarla desde el directorio: %v", err)
	}
	// El grupo la rechaza como a quien no es miembro.
	if _, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{e.reader.ID}}); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("sumarla al grupo: %v", err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, e.reader.Handle, authz.RoleReader); !errors.Is(err, accounts.ErrOrgVetoed) {
		t.Fatalf("sumarla a mano: %v", err)
	}
	out()
	// Desactivarla desde el directorio sigue funcionando.
	_, err = e.svc.ScimUpdateUser(ctx, p, e.reader.ID, accounts.ScimUserInput{Active: ptr(false)})
	must(err)

	_, err = e.q.UnblockInOrg(ctx, store.UnblockInOrgParams{OrgID: e.org.ID, UserID: e.reader.ID})
	must(err)
	_, err = e.svc.ScimUpdateUser(ctx, p, e.reader.ID, accounts.ScimUserInput{Active: ptr(true)})
	must(err)
	if e.memberRole(t, e.org, e.reader.ID) == "" {
		t.Fatal("sin veto, el directorio ya puede volver a sumarla")
	}
}

// Vetado es vetado: no recibe rol en ningún proyecto de la organización, tampoco como persona de fuera ni al llegar uno
// traspasado. El que tuviera de antes deja de valer.
func TestVetadoNoRecibeRol(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	block := func(org store.Organization, u store.User) {
		t.Helper()
		must(e.q.BlockInOrg(ctx, store.BlockInOrgParams{OrgID: org.ID, UserID: u.ID, Reason: "spam"}))
	}
	give := func(role authz.Role) error {
		return e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, e.outsider.Handle, role)
	}
	roles := func() int {
		return e.count(t, "SELECT count(*) FROM project_roles_live WHERE project_id = $1 AND user_id = $2", e.proj.ID, e.outsider.ID)
	}

	must(give(authz.RoleReader))
	block(e.org, e.outsider)
	if e.reads(e.outsider, e.proj) || roles() != 0 {
		t.Fatal("con el veto, el rol de antes no vale")
	}
	if err := give(authz.RoleContributor); !errors.Is(err, accounts.ErrOrgVetoed) {
		t.Fatalf("dar un rol a quien está vetado: %v", err)
	}
	_, err := e.q.UnblockInOrg(ctx, store.UnblockInOrgParams{OrgID: e.org.ID, UserID: e.outsider.ID})
	must(err)
	must(give(authz.RoleReader))

	// Traspaso a una organización donde está vetado: llega sin su rol.
	dest := e.otraOrgConRol(t, authz.RoleOwner)
	block(dest, e.outsider)
	_, err = e.svc.TransferProject(ctx, e.caller(e.owner), e.proj, dest, "web")
	must(err)
	if n := e.count(t, "SELECT count(*) FROM project_roles WHERE project_id = $1 AND user_id = $2", e.proj.ID, e.outsider.ID); n != 0 {
		t.Fatalf("llegó con %d roles", n)
	}
}

// De la organización tampoco se quita desde la web a quien el directorio da por activo; irse sí puede, y el directorio quitarlo.
func TestNoSeQuitaDeLaOrganizacionAQuienPusoElDirectorio(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	created, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("nueva@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	remove := func(u uuid.UUID) error { return e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, u) }
	if err := remove(created.ID); !errors.Is(err, accounts.ErrDirectoryMember) || e.memberRole(t, e.org, created.ID) == "" {
		t.Fatalf("quien puso el directorio: %v", err)
	}
	if err := remove(e.reader.ID); err != nil {
		t.Fatalf("quien se sumó a mano: %v", err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, created.ID, accounts.ScimUserInput{Active: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if e.memberRole(t, e.org, created.ID) != "" {
		t.Fatal("el directorio no pudo quitar")
	}
}
