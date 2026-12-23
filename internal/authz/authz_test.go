package authz_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

type world struct {
	pool *pgxpool.Pool
	q    *store.Queries
	az   *authz.Authorizer
	org  store.Organization
	oth  store.Organization

	pub, internal, priv, otherPriv store.Project

	owner, maint, contrib, reader, outsider, teamer store.User
	agentOfContrib, agentOfOrg                      store.User
	team                                            store.Team
}

func (w *world) user(t *testing.T, handle string) store.User {
	t.Helper()
	u, err := w.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (w *world) project(t *testing.T, org store.Organization, slug, vis string) store.Project {
	t.Helper()
	p, err := w.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: vis})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	w := &world{pool: pool, q: q, az: authz.New(q)}
	var err error
	if w.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if w.oth, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	w.pub = w.project(t, w.org, "publico", authz.VisPublic)
	w.internal = w.project(t, w.org, "interno", authz.VisInternal)
	w.priv = w.project(t, w.org, "privado", authz.VisPrivate)
	w.otherPriv = w.project(t, w.oth, "ajeno", authz.VisPrivate)

	w.owner, w.maint, w.contrib = w.user(t, "dueno"), w.user(t, "mante"), w.user(t, "contri")
	w.reader, w.outsider, w.teamer = w.user(t, "lector"), w.user(t, "fuera"), w.user(t, "equipero")
	set := func(u store.User, role string) {
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: w.org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	set(w.owner, "owner")
	set(w.maint, "maintainer")
	set(w.contrib, "contributor")
	set(w.reader, "reader")
	set(w.teamer, "reader")

	if w.team, err = q.CreateTeam(ctx, store.CreateTeamParams{OrgID: w.org.ID, Slug: "core", Name: "Core"}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: w.team.ID, OrgID: w.org.ID, UserID: w.teamer.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectTeamRole(ctx, store.SetProjectTeamRoleParams{OrgID: w.org.ID, ProjectID: w.priv.ID, TeamID: &w.team.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}

	cid := w.contrib.ID
	if w.agentOfContrib, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-contri", DisplayName: "Bot", ResponsibleUserID: &cid}); err != nil {
		t.Fatal(err)
	}
	if w.agentOfOrg, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-acme", DisplayName: "Bot Acme", ResponsibleOrgID: &w.org.ID}); err != nil {
		t.Fatal(err)
	}
	set(w.agentOfOrg, "contributor")
	return w
}

func TestCanProyectos(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	a := func(u store.User) authz.Actor { return authz.ActorOf(u) }
	anon := authz.Anonymous()

	type row struct {
		name  string
		actor authz.Actor
		act   authz.Action
		proj  store.Project
		want  bool
	}
	rows := []row{
		// visibilidad
		{"anónimo lee público", anon, authz.ProjectRead, w.pub, true},
		{"anónimo no lee interno", anon, authz.ProjectRead, w.internal, false},
		{"anónimo no lee privado", anon, authz.ProjectRead, w.priv, false},
		{"anónimo no comenta en público", anon, authz.ProjectComment, w.pub, false},
		{"ajeno logueado lee público", a(w.outsider), authz.ProjectRead, w.pub, true},
		{"ajeno logueado comenta en público", a(w.outsider), authz.ProjectComment, w.pub, true},
		{"ajeno logueado propone en público", a(w.outsider), authz.ProjectPropose, w.pub, true},
		{"ajeno logueado no entra cambios en público", a(w.outsider), authz.ProjectLand, w.pub, false},
		{"ajeno no lee interno", a(w.outsider), authz.ProjectRead, w.internal, false},
		{"ajeno no lee privado", a(w.outsider), authz.ProjectRead, w.priv, false},
		{"lector de la org lee interno", a(w.reader), authz.ProjectRead, w.internal, true},
		{"lector de la org no entra cambios en interno", a(w.reader), authz.ProjectLand, w.internal, false},
		{"contribuidor de la org entra cambios en interno", a(w.contrib), authz.ProjectLand, w.internal, true},
		{"contribuidor de la org entra cambios en público", a(w.contrib), authz.ProjectLand, w.pub, true},
		// privado: el rol de la org no cuenta salvo el dueño
		{"contribuidor de la org no lee privado", a(w.contrib), authz.ProjectRead, w.priv, false},
		{"mantenedor de la org no lee privado", a(w.maint), authz.ProjectRead, w.priv, false},
		{"dueño de la org es dueño de lo privado", a(w.owner), authz.ProjectAccess, w.priv, true},
		// equipo
		{"equipo contribuidor lee privado", a(w.teamer), authz.ProjectRead, w.priv, true},
		{"equipo contribuidor entra cambios en privado", a(w.teamer), authz.ProjectLand, w.priv, true},
		{"equipo contribuidor no aprueba", a(w.teamer), authz.ProjectApprove, w.priv, false},
		// mantenedor
		{"mantenedor aprueba en interno", a(w.maint), authz.ProjectApprove, w.internal, true},
		{"mantenedor ajusta en interno", a(w.maint), authz.ProjectSettings, w.internal, true},
		{"mantenedor no decide el acceso", a(w.maint), authz.ProjectAccess, w.internal, false},
		{"mantenedor no cambia visibilidad", a(w.maint), authz.ProjectVisibility, w.internal, false},
		{"dueño decide el acceso", a(w.owner), authz.ProjectAccess, w.internal, true},
		// otra organización
		{"dueño de una org no toca la ajena", a(w.owner), authz.ProjectRead, w.otherPriv, false},
		// agentes
		{"agente de la org contribuye en interno", a(w.agentOfOrg), authz.ProjectLand, w.internal, true},
		{"agente de la org no lee privado", a(w.agentOfOrg), authz.ProjectRead, w.priv, false},
		{"agente nunca decide acceso", a(w.agentOfOrg), authz.ProjectAccess, w.internal, false},
		{"agente sin acceso no lee interno", a(w.agentOfContrib), authz.ProjectRead, w.internal, false},
		{"agente sin acceso lee público", a(w.agentOfContrib), authz.ProjectRead, w.pub, true},
	}
	for _, r := range rows {
		d, err := w.az.Decide(ctx, r.actor, r.act, authz.ProjectRes(r.proj))
		if err != nil {
			t.Fatalf("%s: %v", r.name, err)
		}
		if d.Allowed != r.want {
			t.Errorf("%s: Can=%v (%s), se esperaba %v", r.name, d.Allowed, d.Reason, r.want)
		}
	}
}

func TestAccesoDirectoYExterno(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	// Un colaborador externo (no es de la org) con acceso directo a un proyecto privado.
	if err := w.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: w.org.ID, ProjectID: w.priv.ID, UserID: &w.outsider.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	ext := authz.ActorOf(w.outsider)
	if !w.az.Can(ctx, ext, authz.ProjectRead, authz.ProjectRes(w.priv)) {
		t.Fatal("el colaborador externo debería leer el proyecto al que lo invitaron")
	}
	if w.az.Can(ctx, ext, authz.ProjectLand, authz.ProjectRes(w.priv)) {
		t.Fatal("un lector no entra cambios")
	}
	if w.az.Can(ctx, ext, authz.OrgRead, authz.OrgRes(w.org.ID)) {
		t.Fatal("un externo no ve la organización")
	}
	// El acceso directo se sube al subir el rol (sin duplicar filas).
	if err := w.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: w.org.ID, ProjectID: w.priv.ID, UserID: &w.outsider.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if !w.az.Can(ctx, ext, authz.ProjectApprove, authz.ProjectRes(w.priv)) {
		t.Fatal("tras subir a mantenedor debería aprobar")
	}
}

func TestOrganizacion(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	org := authz.OrgRes(w.org.ID)
	cases := []struct {
		name string
		u    store.User
		act  authz.Action
		want bool
	}{
		{"lector ve la org", w.reader, authz.OrgRead, true},
		{"externo no ve la org", w.outsider, authz.OrgRead, false},
		{"contribuidor no crea proyectos", w.contrib, authz.OrgProjectCreate, false},
		{"mantenedor crea proyectos", w.maint, authz.OrgProjectCreate, true},
		{"mantenedor gestiona equipos", w.maint, authz.OrgTeamsManage, true},
		{"mantenedor no gestiona miembros", w.maint, authz.OrgMembersManage, false},
		{"dueño gestiona miembros", w.owner, authz.OrgMembersManage, true},
		{"dueño lee la auditoría", w.owner, authz.OrgAudit, true},
		{"mantenedor no lee la auditoría", w.maint, authz.OrgAudit, false},
		{"agente de la org no gestiona equipos", w.agentOfOrg, authz.OrgTeamsManage, false},
	}
	for _, c := range cases {
		if got := w.az.Can(ctx, authz.ActorOf(c.u), c.act, org); got != c.want {
			t.Errorf("%s: Can=%v, se esperaba %v", c.name, got, c.want)
		}
	}
	if w.az.Can(ctx, authz.Anonymous(), authz.OrgRead, org) {
		t.Error("un anónimo no ve la organización")
	}
}

func TestAgentes(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	mine := authz.AgentRes(w.agentOfContrib)
	if !w.az.Can(ctx, authz.ActorOf(w.contrib), authz.AgentManage, mine) {
		t.Error("el responsable gestiona a su agente")
	}
	if w.az.Can(ctx, authz.ActorOf(w.reader), authz.AgentManage, mine) {
		t.Error("otra persona no gestiona al agente")
	}
	if w.az.Can(ctx, authz.ActorOf(w.agentOfContrib), authz.AgentManage, mine) {
		t.Error("un agente no se gestiona a sí mismo")
	}
	byOrg := authz.AgentRes(w.agentOfOrg)
	if !w.az.Can(ctx, authz.ActorOf(w.maint), authz.AgentManage, byOrg) {
		t.Error("un mantenedor de la org gestiona los agentes de la org")
	}
	if w.az.Can(ctx, authz.ActorOf(w.contrib), authz.AgentManage, byOrg) {
		t.Error("un contribuidor no gestiona los agentes de la org")
	}
	if !w.az.Can(ctx, authz.ActorOf(w.reader), authz.AgentCreate, authz.UserRes(w.reader.ID)) {
		t.Error("cualquier persona crea agentes propios")
	}
	if w.az.Can(ctx, authz.ActorOf(w.reader), authz.AgentCreate, authz.UserRes(w.contrib.ID)) {
		t.Error("no se crean agentes a nombre de otro")
	}
	if w.az.Can(ctx, authz.ActorOf(w.agentOfOrg), authz.AgentCreate, authz.UserRes(w.agentOfOrg.ID)) {
		t.Error("un agente no crea agentes")
	}
}

// Las respuestas guardadas son de una persona y de su propia cuenta; un token las toca solo si lleva el permiso, también el
// limitado a proyectos concretos (es de cuenta, no de proyecto).
func TestRespuestasGuardadas(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	own := authz.UserRes(w.reader.ID)
	if !w.az.Can(ctx, authz.ActorOf(w.reader), authz.UserReplies, own) {
		t.Error("una persona administra sus respuestas guardadas")
	}
	if w.az.Can(ctx, authz.ActorOf(w.reader), authz.UserReplies, authz.UserRes(w.contrib.ID)) {
		t.Error("no las de otra persona")
	}
	if w.az.Can(ctx, authz.Anonymous(), authz.UserReplies, own) {
		t.Error("un anónimo no")
	}
	if w.az.Can(ctx, authz.ActorOf(w.agentOfOrg), authz.UserReplies, authz.UserRes(w.agentOfOrg.ID)) {
		t.Error("un agente no tiene respuestas guardadas")
	}
	person := authz.ActorOf(w.reader)
	only := func(ps map[uuid.UUID]bool, acts ...authz.Action) authz.Actor {
		m := map[authz.Action]bool{}
		for _, a := range acts {
			m[a] = true
		}
		return person.WithToken(authz.TokenScope{ID: uuid.New(), Permissions: m, ProjectIDs: ps})
	}
	if w.az.Can(ctx, only(nil, authz.UserRead), authz.UserReplies, own) {
		t.Error("user.read no basta para las respuestas guardadas")
	}
	if !w.az.Can(ctx, only(nil, authz.UserReplies), authz.UserReplies, own) {
		t.Error("un token con user.saved_replies las administra")
	}
	if !w.az.Can(ctx, only(map[uuid.UUID]bool{w.pub.ID: true}, authz.UserReplies), authz.UserReplies, own) {
		t.Error("un token limitado a proyectos también: es de cuenta")
	}
	if !authz.IsTokenGrantable(authz.UserReplies) || authz.ActionLabel(authz.UserReplies) == string(authz.UserReplies) {
		t.Error("user.saved_replies va en los tokens y tiene descripción")
	}
}

func TestDarRolAlAgente(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	// El contribuidor (responsable) puede darle a su agente hasta contributor en un proyecto donde él es contribuidor.
	contrib := authz.ActorOf(w.contrib)
	if !w.az.CanGrant(ctx, contrib, w.internal, w.agentOfContrib, authz.RoleContributor) {
		t.Error("el responsable debería poder darle contributor a su agente")
	}
	if w.az.CanGrant(ctx, contrib, w.internal, w.agentOfContrib, authz.RoleMaintainer) {
		t.Error("no se da más rol del que se tiene")
	}
	if w.az.CanGrant(ctx, contrib, w.internal, w.agentOfOrg, authz.RoleReader) {
		t.Error("solo a sus propios agentes")
	}
	if w.az.CanGrant(ctx, contrib, w.priv, w.reader, authz.RoleReader) {
		t.Error("a otras personas solo da acceso el dueño")
	}
	if !w.az.CanGrant(ctx, authz.ActorOf(w.owner), w.priv, w.reader, authz.RoleMaintainer) {
		t.Error("el dueño da cualquier rol")
	}
	if w.az.CanGrant(ctx, contrib.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectLand: true}}), w.internal, w.agentOfContrib, authz.RoleReader) {
		t.Error("un token no concede accesos")
	}
}

func TestTokens(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	scope := func(ps map[uuid.UUID]bool, acts ...authz.Action) authz.TokenScope {
		m := map[authz.Action]bool{}
		for _, a := range acts {
			m[a] = true
		}
		return authz.TokenScope{ID: uuid.New(), Permissions: m, ProjectIDs: ps}
	}
	owner := authz.ActorOf(w.owner)
	// Un token del dueño solo con lectura no puede entrar cambios aunque el dueño sí pueda.
	ro := owner.WithToken(scope(nil, authz.ProjectRead))
	if !w.az.Can(ctx, ro, authz.ProjectRead, authz.ProjectRes(w.priv)) {
		t.Error("el token de lectura lee")
	}
	if w.az.Can(ctx, ro, authz.ProjectLand, authz.ProjectRes(w.priv)) {
		t.Error("el token de lectura no entra cambios")
	}
	// Un token de un lector con permiso de land no sube de nivel: manda el titular.
	rd := authz.ActorOf(w.reader).WithToken(scope(nil, authz.ProjectLand))
	if w.az.Can(ctx, rd, authz.ProjectLand, authz.ProjectRes(w.internal)) {
		t.Error("el token no supera a su titular")
	}
	// Alcance por proyecto.
	one := owner.WithToken(scope(map[uuid.UUID]bool{w.internal.ID: true}, authz.ProjectRead, authz.ProjectLand))
	if !w.az.Can(ctx, one, authz.ProjectLand, authz.ProjectRes(w.internal)) {
		t.Error("el proyecto del token sí")
	}
	if w.az.Can(ctx, one, authz.ProjectRead, authz.ProjectRes(w.pub)) {
		t.Error("otro proyecto, aunque sea público, no")
	}
	if w.az.Can(ctx, one, authz.OrgRead, authz.OrgRes(w.org.ID)) {
		t.Error("un token por proyecto no ve la organización")
	}
	// Las acciones de permisos no se pueden llevar en un token.
	adm := owner.WithToken(scope(nil, authz.ProjectAccess))
	for _, g := range authz.TokenGrantable {
		if g == authz.ProjectAccess {
			t.Fatal("ProjectAccess no puede ser grantable")
		}
	}
	if authz.IsTokenGrantable(authz.ProjectAccess) || authz.IsTokenGrantable(authz.OrgMembersManage) || authz.IsTokenGrantable(authz.TokenManage) {
		t.Error("las acciones de permisos no van en tokens")
	}
	_ = adm
}

func TestDesactivadoYAdmin(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if err := w.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: w.owner.ID, DisabledAt: tsNow()}); err != nil {
		t.Fatal(err)
	}
	u, _ := w.q.GetUser(ctx, w.owner.ID)
	if w.az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(w.pub)) {
		t.Error("una cuenta desactivada no puede nada, ni siquiera leer lo público")
	}
	admin := authz.Actor{ID: uuid.New(), Kind: "person", Admin: true}
	if !w.az.Can(ctx, admin, authz.ProjectAccess, authz.ProjectRes(w.otherPriv)) {
		t.Error("el administrador de la instalación decide el acceso en cualquier proyecto")
	}
}

// VisibleProjects y VisibleAmong tienen que coincidir con Can(ProjectRead) proyecto por proyecto, para cada tipo de actor.
func TestListaCoincideConCan(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	all, err := w.q.ListAllProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	actors := map[string]authz.Actor{"anónimo": authz.Anonymous()}
	for _, u := range []store.User{w.owner, w.maint, w.contrib, w.reader, w.outsider, w.teamer, w.agentOfContrib, w.agentOfOrg} {
		actors[u.Handle] = authz.ActorOf(u)
	}
	actors["admin"] = authz.Actor{ID: uuid.New(), Kind: "person", Admin: true}
	for name, actor := range actors {
		visible, err := w.az.ReadableProjects(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		in := map[uuid.UUID]bool{}
		for _, p := range visible {
			in[p.ID] = true
		}
		ids := make([]uuid.UUID, len(all))
		for i, p := range all {
			ids[i] = p.ID
		}
		some, err := w.az.ReadableAmong(ctx, actor, ids)
		if err != nil {
			t.Fatal(err)
		}
		among := map[uuid.UUID]bool{}
		for _, p := range some {
			among[p.ID] = true
		}
		for _, p := range all {
			want := w.az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p))
			if want != in[p.ID] || want != among[p.ID] {
				t.Errorf("%s sobre %s: Can=%v, la lista dice %v y entre unos cuantos %v", name, p.Slug, want, in[p.ID], among[p.ID])
			}
		}
		// Lo que se le lista es lo mismo, salvo lo que solo alcanza por administrar la instalación.
		listed, err := w.az.VisibleProjects(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		plain := actor
		plain.Admin = false
		for _, p := range all {
			has := slices.ContainsFunc(listed, func(l store.Project) bool { return l.ID == p.ID })
			if want := w.az.Can(ctx, plain, authz.ProjectRead, authz.ProjectRes(p)); actor.Admin && want != has {
				t.Errorf("%s sobre %s: en su lista %v, sin administrar podría %v", name, p.Slug, has, want)
			}
		}
	}
}

func TestRolesOrden(t *testing.T) {
	if !authz.RoleOwner.AtLeast(authz.RoleReader) || authz.RoleReader.AtLeast(authz.RoleContributor) || authz.RoleNone.AtLeast(authz.RoleReader) {
		t.Fatal("la escala de roles está mal")
	}
	if _, err := authz.ParseRole("admin"); err == nil {
		t.Fatal("admin no es un rol")
	}
}

func tsNow() pgtype.Timestamptz { return pgtype.Timestamptz{Time: time.Now(), Valid: true} }
