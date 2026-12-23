package accounts_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secret"
	"jighub/internal/store"
)

func enUnMes() *time.Time {
	t := time.Now().UTC().Add(30 * 24 * time.Hour).Truncate(24 * time.Hour)
	return &t
}

// vence deja el acceso vencido hace un segundo, sin que ningún trabajo haya pasado.
func (e *env) vence(t *testing.T, u store.User, p store.Project) {
	t.Helper()
	e.exec(t, "UPDATE project_roles SET expires_at = now() - interval '1 second' WHERE project_id = $1 AND user_id = $2", p.ID, u.ID)
}

// fechaDe es la fecha guardada del acceso y quién la puso.
func (e *env) fechaDe(t *testing.T, u store.User, p store.Project) (pgtype.Timestamptz, *uuid.UUID) {
	t.Helper()
	var at pgtype.Timestamptz
	var by *uuid.UUID
	if err := e.pool.QueryRow(context.Background(), "SELECT expires_at, expires_set_by FROM project_roles WHERE project_id = $1 AND user_id = $2", p.ID, u.ID).Scan(&at, &by); err != nil {
		t.Fatal(err)
	}
	return at, by
}

func (e *env) accesoID(t *testing.T, u store.User) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), "SELECT id FROM project_roles WHERE project_id = $1 AND user_id = $2", e.proj.ID, u.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAccesoCaducadoDejaDeValerEnElActo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleContributor, enUnMes()); err != nil {
		t.Fatal(err)
	}
	if !e.reads(e.outsider, e.proj) || len(e.external(t)) != 1 {
		t.Fatal("antes de la fecha el acceso vale")
	}
	e.vence(t, e.outsider, e.proj)
	// Sin trabajo de por medio.
	if e.reads(e.outsider, e.proj) {
		t.Error("sigue leyendo después de la fecha")
	}
	if _, err := e.q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: e.proj.ID, Member: e.outsider.ID}); err == nil {
		t.Error("el rol directo sigue contando")
	}
	if rows := e.external(t); len(rows) != 0 {
		t.Errorf("sigue en los externos: %+v", rows)
	}
	rows, err := e.q.ListProjectRoles(ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.UserHandle == "fuera" {
			t.Error("sigue en la lista de accesos")
		}
	}
}

func TestCaducidadLaPoneQuienDaElRolYNoAlcanzaADuenos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)
	wantKind(t, e.svc.SetProjectUserRoleUntil(ctx, owner, e.proj, "fuera", authz.RoleOwner, enUnMes()), accounts.KindInvalid, "un dueño no caduca")
	ayer := time.Now().Add(-24 * time.Hour)
	wantKind(t, e.svc.SetProjectUserRoleUntil(ctx, owner, e.proj, "fuera", authz.RoleReader, &ayer), accounts.KindInvalid, "fecha pasada")

	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, "fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	jefa := e.nueva(t, "jefa")
	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, jefa.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	id := e.accesoID(t, e.outsider)
	for _, u := range []store.User{e.reader, jefa, e.outsider} {
		wantKind(t, e.svc.SetProjectRoleExpiry(ctx, e.caller(u), e.proj, id, enUnMes()), accounts.KindForbidden, u.Handle+" pone una fecha")
	}
	until := enUnMes()
	if err := e.svc.SetProjectRoleExpiry(ctx, owner, e.proj, id, until); err != nil {
		t.Fatal(err)
	}
	if at, by := e.fechaDe(t, e.outsider, e.proj); !at.Valid || !at.Time.Equal(*until) || by == nil || *by != e.owner.ID {
		t.Fatalf("fecha guardada: %+v %v", at, by)
	}
	// Cambiar el rol no la quita; quien no puede dar el rol tampoco la quita.
	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.SetProjectRoleExpiry(ctx, e.caller(jefa), e.proj, id, nil), accounts.KindForbidden, "quitar la fecha sin poder")
	if at, _ := e.fechaDe(t, e.outsider, e.proj); !at.Valid {
		t.Fatal("cambiar el rol perdió la fecha")
	}
	if err := e.svc.SetProjectRoleExpiry(ctx, owner, e.proj, id, nil); err != nil {
		t.Fatal(err)
	}
	if at, by := e.fechaDe(t, e.outsider, e.proj); at.Valid || by != nil {
		t.Fatalf("la fecha no se quitó: %+v %v", at, by)
	}
	// Nombrar dueño quita la fecha, y la base no admite ponérsela.
	if err := e.svc.SetProjectRoleExpiry(ctx, owner, e.proj, id, until); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, "fuera", authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	e.vence(t, e.outsider, e.proj)
	if at, _ := e.fechaDe(t, e.outsider, e.proj); at.Valid {
		t.Fatal("un dueño quedó con fecha")
	}
	if !contains(e.auditActions(t), audit.ProjectRoleExpiry+":ok") {
		t.Errorf("sin auditoría: %v", e.auditActions(t))
	}
}

// apoyo es todo lo que una cuenta y su agente dejan funcionando gracias a su acceso a e.proj.
type apoyo struct {
	bot                    store.User
	solo, ambos, delBot    string // tokens: limitado al proyecto, a este y a otro, y el del agente
	sesion, ancha, maquina uuid.UUID
	runner                 uuid.UUID
	otro                   store.Project
	revocados              []uuid.UUID
}

// apoyado da a u acceso con fecha a e.proj y deja cosas vivas apoyadas en él.
func (e *env) apoyado(t *testing.T, u store.User) *apoyo {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a := &apoyo{otro: e.privado(t, "otro")}
	must(e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, u.Handle, authz.RoleContributor, enUnMes()))
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: a.otro.ID, UserID: &u.ID, Role: "reader"}))
	var err error
	a.bot, err = e.svc.CreateAgent(ctx, e.caller(u), accounts.AgentInput{Handle: "bot-" + u.Handle})
	must(err)
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.proj.ID, UserID: &a.bot.ID, Role: "contributor"}))
	e.svc.RunnerRevoked = func(_ context.Context, id uuid.UUID, _ string) { a.revocados = append(a.revocados, id) }

	later := pgtype.Timestamptz{Time: time.Now().Add(60 * 24 * time.Hour), Valid: true}
	token := func(owner store.User, raw string, projects ...uuid.UUID) string {
		_, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: owner.ID, Name: raw, Prefix: "jh_pat_x", TokenHash: secret.Hash(raw), ProjectIds: projects,
			Permissions: []string{"project.read", "project.land"}, CreatedBy: &u.ID, ExpiresAt: later})
		must(err)
		return raw
	}
	a.solo = token(u, "solo-"+u.Handle, e.proj.ID)
	a.ambos = token(u, "ambos-"+u.Handle, e.proj.ID, a.otro.ID)
	a.delBot = token(a.bot, "bot-"+u.Handle, e.proj.ID)

	app, err := e.q.GetOAuthAppByClientID(ctx, "jig")
	must(err)
	grant := func(account store.User, key string, projects ...uuid.UUID) uuid.UUID {
		g, err := e.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: app.ID, UserID: account.ID, Scopes: []string{"project.read"},
			ProjectIds: projects, Jkt: key + u.Handle, ApprovedBy: &u.ID, Machine: "portátil"})
		must(err)
		return g.ID
	}
	a.sesion = grant(u, "sesion", e.proj.ID)
	a.ancha = grant(u, "ancha", e.proj.ID, a.otro.ID)
	a.maquina = grant(a.bot, "maquina", e.proj.ID)
	r, err := e.q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: e.org.ID, OwnerUserID: u.ID, Name: "suyo", Jkt: "r" + u.Handle, PublicJwk: []byte(`{}`)})
	must(err)
	a.runner = r.ID
	_, err = e.q.AddRunnerProject(ctx, store.AddRunnerProjectParams{RunnerID: r.ID, ProjectID: e.proj.ID, AddedBy: &u.ID})
	must(err)
	return a
}

// cortado comprueba que nada de lo apoyado en e.proj sigue vivo.
func (e *env) cortado(t *testing.T, a *apoyo) {
	t.Helper()
	ctx := context.Background()
	for _, raw := range []string{a.solo, a.delBot} {
		if _, err := e.q.GetTokenByHash(ctx, secret.Hash(raw)); err == nil {
			t.Errorf("el token %s sigue vivo", raw)
		}
	}
	for _, id := range []uuid.UUID{a.sesion, a.maquina} {
		if g, err := e.q.GetOAuthGrant(ctx, id); err != nil || !g.RevokedAt.Valid {
			t.Errorf("una sesión de máquina sigue viva (%v)", err)
		}
	}
	if list, err := e.q.ListRunnerProjects(ctx, a.runner); err != nil || len(list) != 0 {
		t.Errorf("el runner sigue en el proyecto: %v %+v", err, list)
	}
	if _, err := e.q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: e.proj.ID, Member: a.bot.ID}); err == nil {
		t.Error("su agente conserva el acceso")
	}
	if e.reads(a.bot, e.proj) {
		t.Error("su agente sigue leyendo el proyecto")
	}
	var reach int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL AND $1 = ANY(project_ids)`, e.proj.ID).Scan(&reach); err != nil || reach != 0 {
		t.Errorf("tokens vivos que aún nombran el proyecto: %d %v", reach, err)
	}
}

func (e *env) retirar(t *testing.T, want int) {
	t.Helper()
	if n, err := e.svc.RetireExpiredAccess(context.Background(), 100); err != nil || n != want {
		t.Fatalf("retirados: %d %v, quería %d", n, err, want)
	}
}

// Un externo al que no le queda ningún otro acceso se corta como al quitarle todo.
func TestCaducarElUnicoAccesoDeUnExternoCortaTodo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.apoyado(t, e.outsider)
	// Sin el otro proyecto: este es lo único que tiene en la organización.
	e.exec(t, "DELETE FROM project_roles WHERE project_id = $1", a.otro.ID)
	e.retirar(t, 0) // con la fecha por llegar no se toca nada
	e.vence(t, e.outsider, e.proj)
	e.retirar(t, 1)
	e.cortado(t, a)
	if r, err := e.q.GetRunner(ctx, a.runner); err != nil || !r.RevokedAt.Valid {
		t.Errorf("el runner sigue vivo (%v)", err)
	}
	if !slices.Equal(a.revocados, []uuid.UUID{a.runner}) {
		t.Errorf("jigd no se enteró: %v", a.revocados)
	}
	if !contains(e.auditActions(t), audit.ProjectRoleExpired+":ok") {
		t.Errorf("sin auditoría: %v", e.auditActions(t))
	}
	e.retirar(t, 0)
}

// Quien sigue en la organización pierde lo de ese proyecto y conserva lo demás.
func TestCaducarCortaSoloLoDeEseProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.apoyado(t, e.reader)
	e.vence(t, e.reader, e.proj)
	e.retirar(t, 1)
	e.cortado(t, a)
	got, err := e.q.GetTokenByHash(ctx, secret.Hash(a.ambos))
	if err != nil || !slices.Equal(got.ProjectIds, []uuid.UUID{a.otro.ID}) {
		t.Errorf("el token de dos proyectos se queda con el otro: %+v %v", got.ProjectIds, err)
	}
	g, err := e.q.GetOAuthGrant(ctx, a.ancha)
	if err != nil || g.RevokedAt.Valid || !slices.Equal(g.ProjectIds, []uuid.UUID{a.otro.ID}) {
		t.Errorf("la autorización de dos proyectos se queda con el otro: %+v %v", g, err)
	}
	if r, err := e.q.GetRunner(ctx, a.runner); err != nil || r.RevokedAt.Valid {
		t.Errorf("su runner no se revoca: sigue en la organización (%v)", err)
	}
	if !e.reads(e.reader, a.otro) {
		t.Error("perdió el otro proyecto")
	}
}

// Volver a dar acceso antes de que pase el trabajo corta primero: lo de antes no revive.
func TestVolverADarAccesoNoResucitaLoVencido(t *testing.T) {
	e := newEnv(t)
	a := e.apoyado(t, e.reader)
	e.vence(t, e.reader, e.proj)
	if err := e.svc.SetProjectUserRole(context.Background(), e.caller(e.owner), e.proj, e.reader.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	e.cortado(t, a)
	if at, _ := e.fechaDe(t, e.reader, e.proj); at.Valid {
		t.Error("el acceso nuevo heredó la fecha vencida")
	}
	if !e.reads(e.reader, e.proj) {
		t.Error("el acceso nuevo no vale")
	}
}

func TestEnlaceConFechaDeCaducidad(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	until := enUnMes()
	token, _, err := e.svc.CreateProjectInvitationUntil(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "", until)
	if err != nil {
		t.Fatal(err)
	}
	ana := e.nueva(t, "ana")
	if _, err := e.svc.AcceptInvitation(ctx, e.caller(ana), token); err != nil {
		t.Fatal(err)
	}
	if at, by := e.fechaDe(t, ana, e.proj); !at.Valid || !at.Time.Equal(*until) || by == nil || *by != e.owner.ID {
		t.Fatalf("fecha del acceso: %+v %v", at, by)
	}
	// Pasada la fecha del acceso, el enlace sin usar no sirve aunque él no haya vencido.
	token, inv, err := e.svc.CreateProjectInvitationUntil(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "", until)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, "UPDATE org_invitations SET access_expires_at = now() - interval '1 second' WHERE id = $1", inv.ID)
	enlaceGone(t, e, token, uuid.Nil, "fecha del acceso pasada")
}

func TestInvitacionPorNombreConFecha(t *testing.T) {
	e, ana := nube(t)
	ctx := context.Background()
	until := enUnMes()
	if err := e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, ana.Handle, authz.RoleContributor, until); err != nil {
		t.Fatal(err)
	}
	if err := e.contesta(ana, e.pendiente(t, ana), true); err != nil {
		t.Fatal(err)
	}
	if at, by := e.fechaDe(t, ana, e.proj); !at.Valid || !at.Time.Equal(*until) || by == nil || *by != e.owner.ID {
		t.Fatalf("fecha del acceso: %+v %v", at, by)
	}
}

func TestTraspasoConservaLaFecha(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dest := e.otraOrgConRol(t, authz.RoleOwner)
	until := enUnMes()
	if err := e.svc.SetProjectUserRoleUntil(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleContributor, until); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.TransferProject(ctx, e.caller(e.owner), e.proj, dest, "web"); err != nil {
		t.Fatal(err)
	}
	if at, _ := e.fechaDe(t, e.outsider, e.proj); !at.Valid || !at.Time.Equal(*until) {
		t.Fatalf("la fecha se perdió al traspasar: %+v", at)
	}
}

// Una consulta que lea project_roles a secas daría por bueno un acceso vencido. Las de esta lista necesitan la tabla entera
// (borrar, fechar, contar lo que queda guardado o entregar a alguien sus propios datos). DeleteVetoedProjectRoles solo borra,
// antes de un traspaso, a quien el destino vetó: por la vista se dejaría las filas vencidas y viajarían con el proyecto. Lo mismo
// DropAgentProjectRolesOutside con los de un agente que cambia de responsable. ListCustomRoles cuenta los titulares guardados y
// ListCustomRoleProjects mira también los vencidos: quien edita un rol propio debe tener lo que añade allí donde se puede reactivar.
func TestNadieLeeLosAccesosVencidos(t *testing.T) {
	entera := map[string]bool{
		"ListDatedProjectRoles": true, "ListExpiredProjectRoles": true, "DeleteExpiredProjectRole": true, "GetProjectRoleChain": true,
		"CountAccessLeft": true, "DeleteProjectRole": true, "DeleteDirectProjectRoles": true,
		"BajaBloquearOrgs": true, "BajaPertenencias": true, "CortarRolesEnOrg": true, "MisDatosAccesos": true, "ScimDeleteProjectRolesOfUser": true,
		"DeleteVetoedProjectRoles":     true,
		"DropAgentProjectRolesOutside": true, "ListCustomRoles": true, "ListCustomRoleProjects": true,
	}
	files, err := filepath.Glob("../store/queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no se encontraron las consultas", err)
	}
	lee := regexp.MustCompile(`(?i)\b(from|join)\s+project_roles\b`)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := ""
		for _, line := range strings.Split(string(raw), "\n") {
			if rest, ok := strings.CutPrefix(line, "-- name: "); ok {
				name = strings.Fields(rest)[0]
			}
			code, _, _ := strings.Cut(line, "--")
			if lee.MatchString(code) && !entera[name] {
				t.Errorf("%s: %s lee project_roles; usa project_roles_live", filepath.Base(f), name)
			}
		}
	}
}
