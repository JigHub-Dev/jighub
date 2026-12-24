package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type env struct {
	pool *pgxpool.Pool
	q    *store.Queries
	svc  *accounts.Service
	org  store.Organization
	proj store.Project

	admin, owner, maint, reader, outsider store.User
}

func (e *env) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.7"}
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	e := &env{pool: pool, q: q, svc: accounts.New(pool, authz.New(q))}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.admin, e.owner, e.maint, e.reader, e.outsider = mk("admin"), mk("dueno"), mk("mante"), mk("lector"), mk("fuera")
	if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: e.admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	e.admin, _ = q.GetUser(ctx, e.admin.ID)
	var err error
	if e.org, err = e.svc.CreateOrg(ctx, e.caller(e.admin), "acme", "Acme", false); err != nil {
		t.Fatal(err)
	}
	for u, r := range map[store.User]authz.Role{e.owner: authz.RoleOwner, e.maint: authz.RoleMaintainer, e.reader: authz.RoleReader} {
		if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, u.Handle, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.owner), e.org, true); err != nil {
		t.Fatal(err)
	}
	if e.proj, err = e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "web", "Web", "", "web", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	return e
}

// alta es la cuenta como si además fuera de la administración: registrar un proyecto que ya existe en jig solo lo hace ella.
func (e *env) alta(u store.User) accounts.Caller {
	c := e.caller(u)
	c.Actor.Admin = true
	return c
}

func wantKind(t *testing.T, err error, k accounts.Kind, what string) {
	t.Helper()
	if accounts.KindOf(err) != k {
		t.Errorf("%s: error %v, se esperaba la clase %d", what, err, k)
	}
}

func (e *env) auditActions(t *testing.T) []string {
	t.Helper()
	rows, err := e.q.ListAuditForOrg(context.Background(), store.ListAuditForOrgParams{OrgID: &e.org.ID, ID: 1 << 62, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Action+":"+r.Result)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestOrganizacionYMiembros(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Solo el administrador crea organizaciones mientras no se abra la creación.
	_, err := e.svc.CreateOrg(ctx, e.caller(e.owner), "otra", "Otra", false)
	wantKind(t, err, accounts.KindForbidden, "un dueño de org no crea organizaciones")
	if err == nil || !strings.Contains(err.Error(), "quien la administra") {
		t.Errorf("la negativa debe decir a quién pedirla: %v", err)
	}
	_, err = e.svc.CreateOrg(ctx, e.caller(e.admin), "static", "Reservada", false)
	wantKind(t, err, accounts.KindInvalid, "nombre reservado")
	_, err = e.svc.CreateOrg(ctx, e.caller(e.admin), "acme", "Repetida", false)
	wantKind(t, err, accounts.KindConflict, "organización repetida")

	// Un mantenedor no gestiona miembros; el dueño sí.
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.maint), e.org, "fuera", authz.RoleReader), accounts.KindForbidden, "mantenedor no suma miembros")
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, "fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, "fuera", authz.RoleReader), accounts.KindConflict, "ya es miembro")
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.owner), e.org, "nadie", authz.RoleReader), accounts.KindNotFound, "cuenta inexistente")

	// El administrador de la instalación no es miembro: la org tiene como dueño a quien se nombró. Aquí el único dueño
	// real es `dueno`; el admin la creó y también quedó dueño. Quitar a ambos no se permite: el último se queda.
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.admin.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.owner.ID), accounts.KindConflict, "el último dueño no se va")
	wantKind(t, e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, e.owner.ID, authz.RoleReader), accounts.KindConflict, "ni se degrada")
	if err := e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, e.maint.ID, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.maint), e.org, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.owner.ID); err != nil {
		t.Fatalf("con otro dueño ya puede irse: %v", err)
	}

	acts := e.auditActions(t)
	for _, want := range []string{"org.created:ok", "org.member.added:ok", "org.member.role:ok", "org.member.removed:ok", "access.denied:denied"} {
		if !contains(acts, want) {
			t.Errorf("falta el evento %s en la auditoría: %v", want, acts)
		}
	}
}

func TestEquiposYAcceso(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.maint), e.org, "core", "Core", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.CreateTeam(ctx, e.caller(e.maint), e.org, "core", "Otra vez", "")
	wantKind(t, err, accounts.KindConflict, "equipo repetido")
	_, err = e.svc.CreateTeam(ctx, e.caller(e.reader), e.org, "x", "X", "")
	wantKind(t, err, accounts.KindForbidden, "un lector no crea equipos")
	// A un equipo solo entran miembros de la organización.
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, "fuera"), accounts.KindInvalid, "externo en un equipo")
	if err := e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, "lector"); err != nil {
		t.Fatal(err)
	}

	az := authz.New(e.q)
	if az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("el lector de la org no ve un proyecto privado")
	}
	// El creador del proyecto es su dueño; el mantenedor de la org que lo creó decide su acceso.
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.maint), e.proj, team.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if !az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectLand, authz.ProjectRes(e.proj)) {
		t.Fatal("el equipo con rol contribuidor entra cambios")
	}
	// Quien no es dueño del proyecto no cambia accesos.
	wantKind(t, e.svc.SetProjectUserRole(ctx, e.caller(e.reader), e.proj, "fuera", authz.RoleReader), accounts.KindForbidden, "contribuidor no da acceso")
	// Colaborador externo y su baja.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if !az.Can(ctx, authz.ActorOf(e.outsider), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("el externo lee")
	}
	roles, err := e.q.ListProjectRoles(ctx, e.proj.ID)
	if err != nil || len(roles) != 3 { // dueño (creador), externo, equipo
		t.Fatalf("roles del proyecto: %v %v", roles, err)
	}
	for _, r := range roles {
		if r.UserHandle == "fuera" {
			if err := e.svc.RemoveProjectRole(ctx, e.caller(e.maint), e.proj, r.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if az.Can(ctx, authz.ActorOf(e.outsider), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("tras quitarle el acceso ya no lee")
	}
	// Quitar de la organización lo saca de los equipos.
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectLand, authz.ProjectRes(e.proj)) {
		t.Fatal("al irse de la org pierde el acceso del equipo")
	}
}

func TestVisibilidad(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	az := authz.New(e.q)
	wantKind(t, ignoreP(e.svc.SetVisibility(ctx, e.caller(e.reader), e.proj, authz.VisPublic)), accounts.KindForbidden, "lector no cambia visibilidad")
	p, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisInternal) // creador = dueño del proyecto
	if err != nil {
		t.Fatal(err)
	}
	if !az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectRead, authz.ProjectRes(p)) {
		t.Fatal("interno: la org lo lee")
	}
	if az.Can(ctx, authz.ActorOf(e.outsider), authz.ProjectRead, authz.ProjectRes(p)) {
		t.Fatal("interno: un externo no")
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), p, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	wantKind(t, ignoreP(e.svc.SetVisibility(ctx, e.caller(e.maint), p, "secreto")), accounts.KindInvalid, "visibilidad inválida")
	if !contains(e.auditActions(t), "project.visibility:ok") {
		t.Fatal("el cambio de visibilidad se audita")
	}
}

func ignoreP(_ store.Project, err error) error { return err }

func TestAgentes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	az := authz.New(e.q)

	// Una persona crea un agente suyo.
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.reader), accounts.AgentInput{Handle: "claude-lector", DisplayName: "Claude de Lector", Bio: "revisa cosas"})
	if err != nil {
		t.Fatal(err)
	}
	if bot.Kind != "agent" || bot.ResponsibleUserID == nil || *bot.ResponsibleUserID != e.reader.ID {
		t.Fatalf("el agente cuelga de su responsable: %+v", bot)
	}
	_, err = e.svc.CreateAgent(ctx, e.caller(e.reader), accounts.AgentInput{Handle: "claude-lector"})
	wantKind(t, err, accounts.KindConflict, "agente repetido")
	_, err = e.svc.CreateAgent(ctx, accounts.Caller{Actor: authz.ActorOf(bot)}, accounts.AgentInput{Handle: "nieto"})
	wantKind(t, err, accounts.KindForbidden, "un agente no crea agentes")
	_, err = e.svc.CreateAgent(ctx, e.caller(e.reader), accounts.AgentInput{Handle: "admin"})
	wantKind(t, err, accounts.KindInvalid, "nombre reservado")

	// Un agente de la organización: el responsable es la org y entra con rol.
	_, err = e.svc.CreateAgent(ctx, e.caller(e.reader), accounts.AgentInput{Handle: "bot-org", Org: &e.org})
	wantKind(t, err, accounts.KindForbidden, "un lector no crea agentes de la org")
	orgBot, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: "bot-org", Org: &e.org})
	if err != nil {
		t.Fatal(err)
	}
	if orgBot.ResponsibleOrgID == nil || *orgBot.ResponsibleOrgID != e.org.ID {
		t.Fatal("el agente de la org cuelga de la org")
	}
	if role, _ := az.OrgRole(ctx, authz.ActorOf(orgBot), e.org.ID); role != authz.RoleContributor {
		t.Fatalf("rol del agente en la org: %q", role)
	}
	_, err = e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: "bot-jefe", Org: &e.org, OrgRole: authz.RoleOwner})
	wantKind(t, err, accounts.KindInvalid, "un agente no es dueño de la org")

	// Perfil: solo el responsable.
	if _, err := e.svc.UpdateAgent(ctx, e.caller(e.reader), bot, accounts.ProfileInput{DisplayName: "Claude", Bio: "nueva bio"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.UpdateAgent(ctx, e.caller(e.outsider), bot, accounts.ProfileInput{DisplayName: "Hackeado"})

	// El responsable da acceso a su agente en un proyecto donde él es contribuidor (sin ser dueño).
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, "lector", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.reader), e.proj, "claude-lector", authz.RoleContributor); err != nil {
		t.Fatalf("el responsable da a su agente hasta su propio rol: %v", err)
	}
	wantKind(t, e.svc.SetProjectUserRole(ctx, e.caller(e.reader), e.proj, "claude-lector", authz.RoleMaintainer), accounts.KindForbidden, "más rol del propio")
	wantKind(t, e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, "claude-lector", authz.RoleOwner), accounts.KindInvalid, "agente dueño de proyecto")
	if !az.Can(ctx, authz.ActorOf(bot), authz.ProjectLand, authz.ProjectRes(e.proj)) {
		t.Fatal("el agente entra cambios en el proyecto")
	}

	// Desactivar al agente lo deja sin nada.
	wantKind(t, e.svc.SetAgentDisabled(ctx, e.caller(e.outsider), bot, true), accounts.KindForbidden, "otro no desactiva")
	if _, err := e.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('\x01', $1, now() + interval '1 day')`, bot.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetAgentDisabled(ctx, e.caller(e.reader), bot, true); err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1`, bot.ID).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("desactivar una cuenta cierra sus sesiones: %d %v", sessions, err)
	}
	bot, _ = e.q.GetUser(ctx, bot.ID)
	if az.Can(ctx, authz.ActorOf(bot), authz.ProjectLand, authz.ProjectRes(e.proj)) {
		t.Fatal("un agente desactivado no puede nada")
	}
	if !contains(e.auditActions(t), "agent.created:ok") {
		t.Fatal("la creación del agente de la org se audita")
	}
}

func TestInvitaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, _, err := e.svc.CreateInvitation(ctx, e.caller(e.maint), e.org, authz.RoleReader, "")
	wantKind(t, err, accounts.KindForbidden, "mantenedor no invita")
	_, _, err = e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleOwner, "")
	wantKind(t, err, accounts.KindInvalid, "no se invita como dueño")
	token, inv, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleContributor, "para Ana")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "jh_inv_") {
		t.Fatalf("prefijo de invitación: %q", token)
	}
	if string(inv.TokenHash) == token || len(inv.TokenHash) != 32 {
		t.Fatal("la invitación solo se guarda como hash")
	}
	got, err := e.svc.LookupInvitation(ctx, token, uuid.Nil)
	if err != nil || got.Org.ID != e.org.ID || got.Inv.Role != "contributor" || got.Project != nil || got.Inviter.ID != e.owner.ID {
		t.Fatalf("buscar invitación: %+v %v", got, err)
	}
	// Se usa una sola vez.
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(e.outsider), token); err != nil {
		t.Fatal(err)
	}
	if role, _ := authz.New(e.q).OrgRole(ctx, authz.ActorOf(e.outsider), e.org.ID); role != authz.RoleContributor {
		t.Fatalf("el invitado entra como contribuidor: %q", role)
	}
	if _, err := e.svc.LookupInvitation(ctx, token, e.outsider.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Fatalf("una invitación usada no se vuelve a ver: %v", err)
	}
	// Revocar.
	_, inv2, _ := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "")
	if err := e.svc.RevokeInvitation(ctx, e.caller(e.owner), e.org, inv2.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RevokeInvitation(ctx, e.caller(e.owner), e.org, inv2.ID), accounts.KindNotFound, "ya revocada")
}

func TestAuditoriaSoloEscritura(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := audit.Write(ctx, e.q, audit.Event{OrgID: &e.org.ID, Action: audit.LoginPasskey, IP: "198.51.100.1"}.By(authz.ActorOf(e.owner))); err != nil {
		t.Fatal(err)
	}
	// Una partición creada después de migrar tiene que nacer protegida.
	if err := audit.EnsurePartitions(ctx, e.q, time.Now().AddDate(1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	var tables []string
	if err := e.pool.QueryRow(ctx, `SELECT array_agg(inhrelid::regclass::text) || 'audit_events'::text
		FROM pg_inherits WHERE inhparent = 'audit_events'::regclass`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if len(tables) < 8 { // la padre, la default y dos tandas de tres meses
		t.Fatalf("faltan particiones: %v", tables)
	}
	// Con la RLS apagada (modo single) y encendida (modo cloud), en la tabla padre y en cada partición suelta.
	app := dbtest.CloudPool(t, e.pool)
	modes := []struct {
		name string
		pool *pgxpool.Pool
		ctx  context.Context
	}{
		{"single", e.pool, ctx},
		{"cloud sin organización", app, ctx},
		{"cloud en su organización", app, rls.WithOrg(ctx, e.org.ID)},
		{"cloud en mantenimiento", app, rls.Maintenance(ctx, "prueba")},
	}
	for _, table := range tables {
		for _, stmt := range []string{"UPDATE " + table + " SET action = 'x'", "DELETE FROM " + table, "TRUNCATE " + table} {
			for _, m := range modes {
				_, err := m.pool.Exec(m.ctx, stmt)
				var pe *pgconn.PgError
				if !errors.As(err, &pe) || !strings.Contains(pe.Message, "solo escritura") {
					t.Errorf("%s: %q debería fallar por ser de solo escritura, dio %v", m.name, stmt, err)
				}
			}
		}
		// Una partición consultada directamente tampoco enseña la auditoría de otra organización.
		var ajenas int
		if err := app.QueryRow(rls.WithOrg(ctx, uuid.New()), "SELECT count(*) FROM "+table+" WHERE org_id IS NOT NULL").Scan(&ajenas); err != nil || ajenas != 0 {
			t.Errorf("%s desde otra organización: %d filas, %v", table, ajenas, err)
		}
	}
	var n int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = $1", audit.LoginPasskey).Scan(&n); err != nil || n != 1 {
		t.Fatalf("el evento sigue ahí: %d %v", n, err)
	}
	// Las particiones del mes y los dos siguientes existen y la función es idempotente.
	if err := audit.EnsurePartitions(ctx, e.q, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := audit.EnsurePartitions(ctx, e.q, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Los auditores solo ven su organización.
	rows, err := e.svc.SearchAudit(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{}, 0, 10)
	if err != nil || len(rows) == 0 {
		t.Fatalf("el dueño lee la auditoría: %v %v", len(rows), err)
	}
	if _, err := e.svc.SearchAudit(ctx, e.caller(e.maint), &e.org, accounts.AuditFilter{}, 0, 10); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("un mantenedor no lee la auditoría: %v", err)
	}
}

// Con la RLS encendida (modo cloud) cada transacción ve solo su organización; apagada no filtra nada.
func TestRLSPorOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateProject(ctx, e.caller(e.admin), other, "secreto", "Secreto", "", "secreto", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	// El usuario de pruebas es superusuario y un superusuario se salta la RLS: se prueba con el rol sin privilegios de la aplicación.
	role := dbtest.AppRole(t, e.pool)
	count := func(rls bool, org uuid.UUID, table string) int {
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
			t.Fatal(err)
		}
		if rls {
			if _, err := tx.Exec(ctx, "SELECT set_config('jighub.rls', 'on', true), set_config('jighub.org_id', $1, true)", org.String()); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, table := range []string{"projects", "org_members", "audit_events"} {
		all := count(false, uuid.Nil, table)
		mine, theirs := count(true, e.org.ID, table), count(true, other.ID, table)
		if mine+theirs != all || mine == 0 || theirs == 0 {
			t.Errorf("%s: con RLS %d + %d, sin RLS %d: debería partirse por organización", table, mine, theirs, all)
		}
	}
	// Sin org fijada y con la RLS encendida no se ve nada.
	if n := count(true, uuid.Nil, "projects"); n != 0 {
		t.Errorf("RLS encendida sin organización: %d filas visibles", n)
	}
	// Y no se puede escribir en otra organización.
	tx, _ := e.pool.Begin(ctx)
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.rls', 'on', true), set_config('jighub.org_id', $1, true)", e.org.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO teams (org_id, slug, name) VALUES ($1, 'colado', 'Colado')", other.ID); err == nil {
		t.Error("la RLS debe impedir escribir en otra organización")
	}
}

type fakeSink struct {
	calls []string
	fail  error
}

func (f *fakeSink) SetPublic(_ context.Context, actor, jigd string, public bool) error {
	f.calls = append(f.calls, fmt.Sprintf("%s:%s:%v", actor, jigd, public))
	return f.fail
}

// Público en jighub es público en jig; interno y privado son privado en jig; si jig no acepta, no se cambia nada.
func TestVisibilidadSeRefleja(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &fakeSink{}
	e.svc.Sink = sink
	p := e.proj // privado, jigd «web», dueño: maint
	set := func(vis string) (store.Project, error) { return e.svc.SetVisibility(ctx, e.caller(e.maint), p, vis) }
	var err error
	if p, err = set(authz.VisInternal); err != nil || len(sink.calls) != 0 {
		t.Fatalf("privado→interno no toca jig: %v %v", err, sink.calls)
	}
	if p, err = set(authz.VisPublic); err != nil || fmt.Sprint(sink.calls) != "[mante:web:true]" {
		t.Fatalf("interno→público: %v %v", err, sink.calls)
	}
	if p, err = set(authz.VisPublic); err != nil || len(sink.calls) != 1 {
		t.Fatalf("público→público no repite: %v %v", err, sink.calls)
	}
	if p, err = set(authz.VisPrivate); err != nil || fmt.Sprint(sink.calls) != "[mante:web:true mante:web:false]" {
		t.Fatalf("público→privado: %v %v", err, sink.calls)
	}
	// Si jig falla, el cambio se deshace y la persona lo sabe.
	sink.fail = errors.New("jigd caído")
	if _, err := set(authz.VisPublic); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("jig falla: %v", err)
	}
	cur, _ := e.q.GetProjectByID(ctx, p.ID)
	if cur.Visibility != authz.VisPrivate {
		t.Fatalf("la visibilidad no debe cambiar si jig no la acepta: %s", cur.Visibility)
	}
	// Un proyecto nuevo público nace público en jig; uno privado se confirma cerrado al momento.
	sink.fail, sink.calls = nil, nil
	if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "abierto", "Abierto", "", "abierto", authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "cerrado", "Cerrado", "", "cerrado", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(sink.calls) != "[mante:abierto:true :cerrado:false]" {
		t.Fatalf("alta de proyectos: %v", sink.calls)
	}
}

// Con una sola conexión en el pool: ningún cupo pide otra con la transacción abierta.
func TestLosCuposNoPidenOtraConexion(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := e.pool.Config()
	cfg.MaxConns = 1
	one, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	svc := accounts.New(one, authz.New(store.New(one)))
	svc.Daily = &accounts.DailyLimit{Pool: one, PerDay: 5}
	svc.AgentsPerPerson = 2
	if _, err := svc.CreateProject(ctx, e.alta(e.maint), e.org, "otro", "Otro", "", "otro", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	bot, err := svc.CreateAgent(ctx, e.caller(e.outsider), accounts.AgentInput{Handle: "bot"})
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{true, false} {
		if err := svc.SetAgentDisabled(ctx, e.caller(e.outsider), bot, off); err != nil {
			t.Fatal(err)
		}
	}
}

// Dos altas a la vez no se saltan el tope de agentes; los desactivados no cuentan, pero reactivar vuelve a mirarlo; la
// administración no lo tiene y puede subírselo a una persona.
func TestTopeDeAgentesPorPersona(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.AgentsPerPerson = 2
	ana := e.caller(e.outsider)
	create := func(h string) (store.User, error) { return e.svc.CreateAgent(ctx, ana, accounts.AgentInput{Handle: h}) }
	errs := make(chan error, 6)
	for i := range cap(errs) {
		go func() {
			_, err := create(fmt.Sprintf("bot-%d", i))
			errs <- err
		}()
	}
	created := 0
	for range cap(errs) {
		if err := <-errs; err == nil {
			created++
		} else {
			wantKind(t, err, accounts.KindConflict, "alta por encima del tope")
		}
	}
	if created != 2 {
		t.Fatalf("se crearon %d agentes con un tope de 2", created)
	}
	agents, err := e.q.ListAgentsOfUser(ctx, &e.outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := agents[0]
	if err := e.svc.SetAgentDisabled(ctx, ana, old, true); err != nil {
		t.Fatal(err)
	}
	if _, err := create("relevo"); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.SetAgentDisabled(ctx, ana, old, false), accounts.KindConflict, "reactivar por encima del tope")
	if _, err := e.svc.AdminSetAgentLimit(ctx, e.caller(e.admin), e.outsider.Handle, 3); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetAgentDisabled(ctx, ana, old, false); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := e.svc.CreateAgent(ctx, e.caller(e.admin), accounts.AgentInput{Handle: fmt.Sprintf("adm-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
}
