package accounts_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// nube es el entorno en el modo de varios clientes: sumar por nombre es invitar.
func nube(t *testing.T) (*env, store.User) {
	t.Helper()
	e := newEnv(t)
	e.svc.EnterpriseAdminOnly = true
	return e, e.newUser(t, "victima")
}

// pendiente es el identificador de la única invitación sin contestar de esa cuenta.
func (e *env) pendiente(t *testing.T, u store.User) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), "SELECT id FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL", u.ID).Scan(&id); err != nil {
		t.Fatalf("la invitación pendiente de @%s: %v", u.Handle, err)
	}
	return id
}

func (e *env) pendientes(t *testing.T, u store.User) int {
	t.Helper()
	return e.count(t, "SELECT count(*) FROM org_member_invites WHERE user_id = $1 AND outcome IS NULL", u.ID)
}

func (e *env) contesta(u store.User, id uuid.UUID, si bool) error {
	var role string // el que la persona vería
	_ = e.pool.QueryRow(context.Background(), "SELECT role FROM org_member_invites WHERE id = $1", id).Scan(&role)
	_, err := e.svc.AnswerInvite(context.Background(), e.caller(u), e.org, id, si, authz.Role(role))
	return err
}

// nadaEnLaOrg comprueba que una invitada sin contestar no es nada en la organización.
func (e *env) nadaEnLaOrg(t *testing.T, u store.User) {
	t.Helper()
	ctx := context.Background()
	if r := e.memberRole(t, e.org, u.ID); r != "" {
		t.Errorf("es miembro (%s) sin haber aceptado", r)
	}
	for _, q := range []string{"SELECT count(*) FROM org_members WHERE user_id = $1", "SELECT count(*) FROM team_members WHERE user_id = $1", "SELECT count(*) FROM project_roles WHERE user_id = $1"} {
		if n := e.count(t, q, u.ID); n != 0 {
			t.Errorf("%s = %d", q, n)
		}
	}
	if orgs, err := e.q.ListOrgsOnProfile(ctx, u.ID); err != nil || len(orgs) != 0 {
		t.Errorf("sale en su perfil: %v %v", orgs, err)
	}
	if authz.New(e.q).Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Error("lee el proyecto privado")
	}
}

func TestEnLaNubeSumarPorNombreEsInvitar(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "core", "Core", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	e.nadaEnLaOrg(t, v)
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, v.Handle), accounts.KindInvalid, "a un equipo sin aceptar")
	wantKind(t, e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, v.ID, authz.RoleOwner), accounts.KindNotFound, "cambiarle el rol")
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader), accounts.KindConflict, "invitar dos veces")
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, "nadie", authz.RoleReader), accounts.KindNotFound, "cuenta inexistente")

	id := e.pendiente(t, v)
	wantKind(t, e.contesta(e.outsider, id, true), accounts.KindNotFound, "otra persona no la acepta")
	wantKind(t, e.contesta(e.owner, id, true), accounts.KindNotFound, "ni quien invitó")
	wantKind(t, e.svc.RevokeMemberInvite(ctx, e.caller(e.maint), e.org, id), accounts.KindForbidden, "un mantenedor no la retira")
	if err := e.contesta(v, id, true); err != nil {
		t.Fatal(err)
	}
	if r := e.memberRole(t, e.org, v.ID); r != string(authz.RoleMaintainer) {
		t.Fatalf("rol al aceptar: %q", r)
	}
	if e.pendientes(t, v) != 0 {
		t.Error("queda pendiente")
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "aceptar dos veces")
}

func TestEnLaNubeRetirarRechazarYCaducar(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	invita := func() uuid.UUID {
		t.Helper()
		if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader); err != nil {
			t.Fatal(err)
		}
		return e.pendiente(t, v)
	}
	id := invita()
	if err := e.svc.RevokeMemberInvite(ctx, e.caller(e.owner), e.org, id); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "retirada")

	id = invita()
	if _, err := e.pool.Exec(ctx, "UPDATE org_member_invites SET expires_at = now() - interval '1 minute' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "vencida")

	id = invita() // la vencida deja sitio
	if err := e.contesta(v, id, false); err != nil {
		t.Fatal(err)
	}
	e.nadaEnLaOrg(t, v)
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader), accounts.KindConflict, "insistir tras un rechazo")
}

func TestEnLaNubeQuienInvitoPierdeElCargo(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, v)
	if _, err := e.pool.Exec(ctx, "UPDATE org_members SET role = 'reader' WHERE user_id = $1", e.owner.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "la baja de dueño la anula")
	// Y al aceptar se vuelve a mirar: la de una administradora que dejó de serlo no vale.
	admin := e.newUser(t, "otra-admin")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	admin, _ = e.q.GetUser(ctx, admin.ID)
	if err := e.svc.AddMember(ctx, e.caller(admin), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE users SET is_instance_admin = false WHERE id = $1", admin.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(v, e.pendiente(t, v), true), accounts.KindConflict, "quien invitó ya no manda")
	e.nadaEnLaOrg(t, v)
}

// Entrar por otro camino o salir no deja una invitación con la que volver.
func TestEnLaNubeLaInvitacionNoSobreviveALaPertenencia(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, v)
	token, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(v), token); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(v), e.org, v.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "vuelve con la invitación vieja")
}

func TestEnLaNubeDuenaYAdministracion(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	// La administración de la instalación también invita; a sí misma se suma.
	if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, v.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	e.nadaEnLaOrg(t, v)
	if err := e.contesta(v, e.pendiente(t, v), true); err != nil {
		t.Fatal(err)
	}
	if r := e.memberRole(t, e.org, v.ID); r != string(authz.RoleOwner) {
		t.Errorf("aceptar la invitación de dueña es consentir: %q", r)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.admin), e.org, e.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, e.admin.Handle, authz.RoleReader); err != nil || e.memberRole(t, e.org, e.admin.ID) == "" {
		t.Errorf("sumarse a sí mismo: %v", err)
	}
}

// Un agente de otra persona lo acepta quien responde por él; el propio entra.
func TestEnLaNubeAgentes(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	suyo, err := e.svc.CreateAgent(ctx, e.caller(v), accounts.AgentInput{Handle: "bot-victima"})
	if err != nil {
		t.Fatal(err)
	}
	mio, err := e.svc.CreateAgent(ctx, e.caller(e.owner), accounts.AgentInput{Handle: "bot-dueno"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, mio.Handle, authz.RoleReader); err != nil || e.memberRole(t, e.org, mio.ID) == "" {
		t.Errorf("el agente propio entra: %v", err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, suyo.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if e.memberRole(t, e.org, suyo.ID) != "" {
		t.Fatal("el agente ajeno no entra sin que lo acepte quien responde por él")
	}
	id := e.pendiente(t, suyo)
	if rows, err := e.q.ListMyMemberInvites(ctx, v.ID); err != nil || len(rows) != 1 || !rows[0].ForAgent {
		t.Errorf("la ve quien responde: %+v %v", rows, err)
	}
	if err := e.contesta(v, id, true); err != nil || e.memberRole(t, e.org, suyo.ID) == "" {
		t.Errorf("aceptada por su responsable: %v", err)
	}
}

func TestEnLaNubeFrenoDiario(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	for i := range accounts.MaxInvitesPerDay {
		u := e.newUser(t, fmt.Sprintf("u%d", i))
		if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, u.Handle, authz.RoleReader); err != nil {
			t.Fatal(err)
		}
	}
	err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader)
	wantKind(t, err, accounts.KindRate, "la siguiente del día")
	if d := tope.RetryIn(err); d <= 23*time.Hour || d > 24*time.Hour || !strings.Contains(err.Error(), "invitaciones en 24 horas") {
		t.Fatalf("el aviso dice cuál, cuánto y cuándo: %v (%v)", err, d)
	}
}

func TestEnLaNubeRolDeProyectoAUnAjeno(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	// Quien ya es de la organización no acepta nada.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, e.reader.Handle, authz.RoleContributor); err != nil || e.pendientes(t, e.reader) != 0 {
		t.Fatalf("a un miembro: %v", err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, v.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	e.nadaEnLaOrg(t, v)
	id := e.pendiente(t, v)
	wantKind(t, e.svc.RevokeMemberInvite(ctx, e.caller(e.owner), e.org, id), accounts.KindNotFound, "no se retira por la ruta de la organización")
	wantKind(t, e.svc.RevokeProjectInvite(ctx, e.caller(e.reader), e.proj, id), accounts.KindForbidden, "sin ser dueña del proyecto")
	if err := e.contesta(v, id, true); err != nil {
		t.Fatal(err)
	}
	if !authz.New(e.q).Can(ctx, authz.ActorOf(v), authz.ProjectRead, authz.ProjectRes(e.proj)) || e.memberRole(t, e.org, v.ID) != "" {
		t.Error("tiene el acceso al proyecto y sigue sin ser de la organización")
	}
	// Ya colabora: cambiarle el rol es directo.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, v.Handle, authz.RoleReader); err != nil || e.pendientes(t, v) != 0 {
		t.Errorf("cambiar el rol de quien ya colabora: %v", err)
	}
	// Retirada.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, e.outsider.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	id = e.pendiente(t, e.outsider)
	if err := e.svc.RevokeProjectInvite(ctx, e.caller(e.maint), e.proj, id); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(e.outsider, id, true), accounts.KindNotFound, "retirada")
}

func TestEnUnaEmpresaSeSumaDirectamente(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, e.outsider.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	otro := e.newUser(t, "otro")
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, otro.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if e.memberRole(t, e.org, e.outsider.ID) == "" || e.count(t, "SELECT count(*) FROM project_roles WHERE user_id = $1", otro.ID) != 1 {
		t.Error("en la instalación de una empresa no hay que aceptar")
	}
	if n := e.count(t, "SELECT count(*) FROM org_member_invites"); n != 0 {
		t.Errorf("no se crean invitaciones: %d", n)
	}
}

func TestScimEnLaNube(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}

	// Una cuenta que el directorio crea nace en la organización.
	nueva, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("nueva@acme.test")})
	if err != nil || !nueva.Active {
		t.Fatalf("cuenta nueva: %+v %v", nueva, err)
	}
	// Una que ya existía queda invitada, y repetirlo no hace otra.
	got, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email})
	if err != nil || got.Active {
		t.Fatalf("cuenta que ya existía: %+v %v", got, err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, v.ID, accounts.ScimUserInput{Active: ptr(true), Role: ptr("maintainer")}); err != nil {
		t.Fatal(err)
	}
	if e.pendientes(t, v) != 1 {
		t.Fatalf("pendientes: %d", e.pendientes(t, v))
	}
	e.nadaEnLaOrg(t, v)
	// Un grupo que la nombra entra sin ella.
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma"), Add: []uuid.UUID{v.ID, nueva.ID}, SetMembers: &[]uuid.UUID{v.ID, nueva.ID}})
	if err != nil || len(g.Members) != 1 {
		t.Fatalf("grupo con una invitada: %+v %v", g, err)
	}
	// La baja anula la invitación; reactivar vuelve a invitar.
	id := e.pendiente(t, v)
	if _, err := e.svc.ScimUpdateUser(ctx, p, v.ID, accounts.ScimUserInput{Active: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "anulada por la baja")
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader), accounts.KindForbidden, "invitar a quien el proveedor dio de baja")
	if _, err := e.svc.ScimUpdateUser(ctx, p, v.ID, accounts.ScimUserInput{Active: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	e.nadaEnLaOrg(t, v)
	if err := e.contesta(v, e.pendiente(t, v), true); err != nil {
		t.Fatal(err)
	}
	after, err := e.svc.ScimGetUser(ctx, p, v.ID)
	if err != nil || !after.Active || after.Role != "maintainer" {
		t.Errorf("tras aceptar: %+v %v", after, err)
	}
}

// Quien está bloqueado por la persona invita igual de cara a él, pero a ella no le llega ni puede aceptarlo.
func TestEnLaNubeElBloqueadoNoInvita(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.q.BlockUser(ctx, store.BlockUserParams{BlockerID: v.ID, BlockedID: e.owner.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatalf("la misma respuesta que sin bloqueo: %v", err)
	}
	id := e.pendiente(t, v)
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader), accounts.KindConflict, "invitar dos veces, igual que sin bloqueo")
	if rows, err := e.q.ListMyMemberInvites(ctx, v.ID); err != nil || len(rows) != 0 {
		t.Fatalf("le llega: %+v %v", rows, err)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "aceptar la de un bloqueado")
	e.nadaEnLaOrg(t, v)
	if err := e.svc.RevokeMemberInvite(ctx, e.caller(e.owner), e.org, id); err != nil {
		t.Fatalf("quien invitó la retira como cualquiera: %v", err)
	}
}

// Quien invitado está en un grupo del proveedor no tumba la operación: con la invitación sin contestar, rechazada, vencida o
// retirada, los demás cambios del grupo entran (quien sale de él pierde el acceso) y la invitada sigue fuera.
func TestEnLaNubeGrupoConInvitadaSinContestar(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("otra@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM org_member_invites WHERE user_id = $1 AND from_directory AND expires_at > now() + interval '10 years'", v.ID); n != 1 {
		t.Fatalf("la del directorio no vence: %d", n)
	}
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
	if err != nil {
		t.Fatal(err)
	}
	quitaYPone := func(estado string) {
		t.Helper()
		if _, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{SetMembers: &[]uuid.UUID{other.ID}}); err != nil {
			t.Fatalf("%s: %v", estado, err)
		}
		got, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{SetMembers: &[]uuid.UUID{v.ID}})
		if err != nil || len(got.Members) != 0 {
			t.Fatalf("%s: quien sale del grupo pierde el acceso: %+v %v", estado, got.Members, err)
		}
	}
	quitaYPone("sin contestar")
	if _, err := e.pool.Exec(ctx, "UPDATE org_member_invites SET expires_at = now() - interval '1 minute' WHERE user_id = $1", v.ID); err != nil {
		t.Fatal(err)
	}
	quitaYPone("vencida")
	if _, err := e.pool.Exec(ctx, "UPDATE org_member_invites SET expires_at = now() + interval '1 day' WHERE user_id = $1", v.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.contesta(v, e.pendiente(t, v), false); err != nil {
		t.Fatal(err)
	}
	quitaYPone("rechazada")
	if _, err := e.pool.Exec(ctx, "UPDATE org_member_invites SET outcome = 'revoked' WHERE user_id = $1", v.ID); err != nil {
		t.Fatal(err)
	}
	quitaYPone("retirada")
	e.nadaEnLaOrg(t, v)
}

// Un acceso de proyecto dado, cambiado o quitado después manda: la invitación vieja ya no vale.
func TestEnLaNubeLaInvitacionViejaNoPisaElRol(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	rol := func() (r string) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, "SELECT coalesce((SELECT role FROM project_roles WHERE project_id = $1 AND user_id = $2), '')", e.proj.ID, v.ID).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, v.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	old := e.pendiente(t, v)
	// Entra en la organización por otro camino (un enlace) y le dan otro rol.
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: v.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if e.pendientes(t, v) != 0 {
		t.Fatal("el cambio directo anula la invitación")
	}
	wantKind(t, e.contesta(v, old, true), accounts.KindNotFound, "aceptar la vieja")
	if rol() != "reader" {
		t.Errorf("rol: %q", rol())
	}
}

// Quien deja de ser dueño, se suspende o se borra ya no tiene invitaciones pendientes.
func TestEnLaNubeQuienDejaDeMandarPierdeSusInvitaciones(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"baja de dueño", "UPDATE org_members SET role = 'maintainer' WHERE user_id = $1"},
		{"suspendida", "UPDATE users SET disabled_at = now() WHERE id = $1"},
		{"cuenta borrada", "UPDATE users SET deleted_at = now() WHERE id = $1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, v := nube(t)
			ctx := context.Background()
			if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, e.outsider.Handle, authz.RoleReader); err != nil {
				t.Fatal(err)
			}
			if _, err := e.pool.Exec(ctx, c.sql, e.owner.ID); err != nil {
				t.Fatal(err)
			}
			if a, b := e.pendientes(t, v), e.pendientes(t, e.outsider); a != 0 || b != 0 {
				t.Fatalf("siguen pendientes: %d %d", a, b)
			}
		})
	}
}

// El cupo diario no se salta borrando proyectos ni invitando a la vez desde dos organizaciones.
func TestEnLaNubeElCupoNoSeSalta(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM member_invites_sent WHERE user_id = $1", e.owner.ID); n != 1 {
		t.Fatalf("la invitación a un proyecto borrado sigue contando: %d", n)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO member_invites_sent (user_id) SELECT $1 FROM generate_series(1, $2)", e.owner.ID, accounts.MaxInvitesPerDay-2); err != nil {
		t.Fatal(err)
	}
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: e.owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 8)
	for i := range cap(errs) {
		u := e.newUser(t, fmt.Sprintf("a%d", i))
		org := []store.Organization{e.org, other}[i%2]
		go func() { errs <- e.svc.AddMember(ctx, e.caller(e.owner), org, u.Handle, authz.RoleReader) }()
	}
	sent := 0
	for range cap(errs) {
		if err := <-errs; err == nil {
			sent++
		} else {
			wantKind(t, err, accounts.KindRate, "sin cupo")
		}
	}
	if sent != 1 {
		t.Fatalf("quedaba una: salieron %d", sent)
	}
}

// Aceptar y retirar toman el cerrojo de la organización, el mismo que expulsar: con él ya cogido por otra transacción esperan,
// y al soltarlo ven lo que esa dejó.
func TestEnLaNubeAceptarYRetirarEsperanElCerrojo(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, v)
	mientras := func(sql string, arg any, op func() error) error {
		t.Helper()
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE", e.org.ID); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- op() }()
		for start := time.Now(); e.count(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = $1", "Lock") == 0; {
			if time.Since(start) > 10*time.Second || len(done) > 0 {
				t.Fatal("no esperó el cerrojo")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if _, err := tx.Exec(ctx, sql, arg); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	err := mientras("UPDATE org_members SET role = 'reader' WHERE user_id = $1", e.owner.ID, func() error {
		return e.svc.RevokeMemberInvite(ctx, e.caller(e.owner), e.org, id)
	})
	wantKind(t, err, accounts.KindForbidden, "retirar sin seguir pudiendo")
	if e.pendientes(t, v) != 1 {
		t.Fatal("sigue pendiente")
	}
	err = mientras("UPDATE org_member_invites SET outcome = 'revoked', closed_at = now() WHERE id = $1", id, func() error {
		return e.contesta(v, id, true)
	})
	wantKind(t, err, accounts.KindNotFound, "aceptar la recién retirada")
	e.nadaEnLaOrg(t, v)
}

// Quien está en un grupo del proveedor antes de aceptar pasa al equipo al entrar: el proveedor no repite el alta. Quitarlo del
// grupo antes de entrar lo olvida.
func TestEnLaNubeElEquipoEsperaALaInvitada(t *testing.T) {
	for _, c := range []struct {
		name string
		then func(uuid.UUID) *accounts.ScimGroupInput
		want int
	}{
		{"sigue en el grupo", nil, 1},
		{"la quitan", func(v uuid.UUID) *accounts.ScimGroupInput { return &accounts.ScimGroupInput{Remove: []uuid.UUID{v}} }, 0},
		{"el grupo entero sin ella", func(uuid.UUID) *accounts.ScimGroupInput { return &accounts.ScimGroupInput{SetMembers: &[]uuid.UUID{}} }, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, v := nube(t)
			ctx := context.Background()
			p, _, _ := e.scimPrincipal(t, e.org, e.admin)
			email := "victima@acme.test"
			if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
				t.Fatal(err)
			}
			g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{v.ID}}); err != nil {
				t.Fatal(err)
			}
			if c.then != nil {
				if _, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, *c.then(v.ID)); err != nil {
					t.Fatal(err)
				}
			}
			e.nadaEnLaOrg(t, v)
			if err := e.contesta(v, e.pendiente(t, v), true); err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, "SELECT count(*) FROM team_members WHERE user_id = $1", v.ID); n != c.want {
				t.Fatalf("en el equipo: %d, se esperaba %d", n, c.want)
			}
		})
	}
}

// Tras un rechazo, el directorio tampoco repite la invitación enseguida, y no recibe un error por ello.
func TestEnLaNubeElDirectorioRespetaElRechazo(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	if err := e.contesta(v, e.pendiente(t, v), false); err != nil {
		t.Fatal(err)
	}
	for _, in := range []accounts.ScimUserInput{{Active: ptr(true)}, {Role: ptr("maintainer")}} {
		if _, err := e.svc.ScimUpdateUser(ctx, p, v.ID, in); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.pendientes(t, v); n != 0 {
		t.Fatalf("repetida tras el rechazo: %d", n)
	}
	e.nadaEnLaOrg(t, v)
}

// Aceptar toma además el cerrojo de la cuenta, el que la desactivación toma exclusivo: con la cuenta cerrándose espera, y
// cuando ya está cerrada no la mete en ningún sitio.
func TestEnLaNubeAceptarEsperaElCierreDeLaCuenta(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, v)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := e.q.WithTx(tx).LockAccountClosing(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.contesta(v, id, true) }()
	for start := time.Now(); e.count(t, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted") == 0; {
		if time.Since(start) > 10*time.Second || len(done) > 0 {
			t.Fatal("no esperó el cerrojo de la cuenta")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET disabled_at = now() WHERE id = $1", v.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wantKind(t, <-done, accounts.KindInvalid, "aceptar con la cuenta ya cerrada")
	e.nadaEnLaOrg(t, v)
}

func (e *env) agenteDe(t *testing.T, handle string, de store.User) store.User {
	t.Helper()
	a, err := e.q.CreateAgent(context.Background(), store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleUserID: &de.ID})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Sacar a la persona, o la baja del directorio, anula las invitaciones de sus agentes: aceptarlas después metería un agente
// suyo. Y tras la baja no se le puede invitar otro.
func TestEnLaNubeElAgenteNoEntraTrasSacarASuResponsable(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	bot := e.agenteDe(t, "bot-victima", v)
	invita := func(u store.User) error {
		return e.svc.AddMember(ctx, e.caller(e.admin), e.org, u.Handle, authz.RoleContributor)
	}
	if err := invita(bot); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, bot)
	if err := invita(v); err != nil {
		t.Fatal(err)
	}
	if err := e.contesta(v, e.pendiente(t, v), true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.admin), e.org, v.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.pendientes(t, bot); n != 0 {
		t.Fatalf("queda la del agente: %d", n)
	}
	wantKind(t, e.contesta(v, id, true), accounts.KindNotFound, "aceptar la del agente tras salir")

	// La baja del directorio, sin ser miembro.
	if err := invita(bot); err != nil {
		t.Fatal(err)
	}
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, v.ID, accounts.ScimUserInput{Active: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if n := e.pendientes(t, bot); n != 0 {
		t.Fatalf("la baja deja la del agente: %d", n)
	}
	wantKind(t, invita(bot), accounts.KindForbidden, "invitar al agente de quien el proveedor dio de baja")
	e.nadaEnLaOrg(t, bot)
}

// La baja por SCIM anula también las invitaciones mandadas a mano, a la organización y a sus proyectos.
func TestScimBajaAnulaInvitacionesManuales(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	proyecto := e.pendiente(t, v)
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, v.ID, accounts.ScimUserInput{Active: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if n := e.pendientes(t, v); n != 0 {
		t.Fatalf("quedan pendientes: %d", n)
	}
	wantKind(t, e.contesta(v, proyecto, true), accounts.KindNotFound, "aceptar el proyecto tras la baja")
	e.nadaEnLaOrg(t, v)
}

// La invitación que dejó el directorio no depende de que quien creó el token siga administrando, mientras la organización
// tenga un proveedor puesto por alguien que sí.
func TestEnLaNubeLaDelDirectorioSobreviveAlCambioDeAdministrador(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, v)
	admin := func(u store.User, si bool) {
		t.Helper()
		if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: si}); err != nil {
			t.Fatal(err)
		}
	}
	admin(e.owner, true)
	admin(e.admin, false)
	wantKind(t, e.contesta(v, id, true), accounts.KindConflict, "sin proveedor de nadie que administre")
	owner, err := e.q.GetUser(ctx, e.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.CreateScimToken(ctx, e.caller(owner), e.org, "Okta nuevo", 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.contesta(v, id, true); err != nil {
		t.Fatalf("con el proveedor renovado: %v", err)
	}
}

// Quien no puede dar acceso a un proyecto no averigua por ahí si un nombre existe.
func TestDarRolSinPermisoNoDelataNombres(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	for _, name := range []string{v.Handle, "nadie-con-este-nombre"} {
		wantKind(t, e.svc.SetProjectUserRole(ctx, e.caller(e.outsider), e.proj, name, authz.RoleReader), accounts.KindForbidden, name)
	}
}

// Retirar la invitación, o quedarse sin token SCIM, olvida los equipos que la esperaban.
func TestEnLaNubeRetirarInvitacionOTokenOlvidaElEquipo(t *testing.T) {
	for _, c := range []string{"retirar la invitación", "retirar el token"} {
		t.Run(c, func(t *testing.T) {
			e, v := nube(t)
			ctx := context.Background()
			p, _, tok := e.scimPrincipal(t, e.org, e.admin)
			email := "victima@acme.test"
			if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
				t.Fatal(err)
			}
			g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{v.ID}}); err != nil {
				t.Fatal(err)
			}
			if c == "retirar el token" {
				if err := e.svc.RevokeScimToken(ctx, e.caller(e.admin), e.org, tok.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := e.svc.RevokeMemberInvite(ctx, e.caller(e.admin), e.org, e.pendiente(t, v)); err != nil {
					t.Fatal(err)
				}
				if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, v.Handle, authz.RoleReader); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.contesta(v, e.pendiente(t, v), true); err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, "SELECT count(*) FROM team_members WHERE user_id = $1", v.ID); n != 0 {
				t.Fatalf("entró en el equipo: %d", n)
			}
		})
	}
}

// A quien rechazó hace poco el directorio no le deja invitación, y la auditoría no dice que la dejó.
func TestEnLaNubeAltaScimTrasRechazoNoDiceInvitada(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := e.contesta(v, e.pendiente(t, v), false); err != nil {
		t.Fatal(err)
	}
	p, _, _ := e.scimPrincipal(t, e.org, e.admin)
	email := "victima@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: v.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: &email}); err != nil {
		t.Fatal(err)
	}
	if n := e.pendientes(t, v); n != 0 {
		t.Fatalf("invitada tras rechazar: %d", n)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'scim.user.create' AND detail ? 'invitada'"); n != 0 {
		t.Fatalf("la auditoría dice «invitada» sin invitación: %d", n)
	}
}
