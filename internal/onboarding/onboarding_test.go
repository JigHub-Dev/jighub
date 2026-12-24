package onboarding_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type jigdEnv struct {
	sock   string
	client *jigd.Client
	srv    *jigdtest.Server
}

// startJigd arranca un jigd real propio (internal/jigdtest): crear, listar y leer se prueban de verdad.
func startJigd(t *testing.T) *jigdEnv {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	s := jigdtest.Start(t)
	return &jigdEnv{sock: s.Socket, client: jigd.New(s.Socket), srv: s}
}

func git(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitServer sirve un repositorio por HTTP (git http-backend). Con `token` pide Basic con ese token.
type gitServer struct {
	*httptest.Server
}

func serveGit(t *testing.T, root, token string) *gitServer {
	t.Helper()
	execPath := git(t, root, nil, "--exec-path")
	h := &cgi.Handler{Path: filepath.Join(execPath, "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	gs := &gitServer{}
	gs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			user, pass, ok := r.BasicAuth()
			if !ok || user != "x-access-token" || pass != token {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				http.Error(w, "Authentication failed", http.StatusUnauthorized)
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(gs.Close)
	return gs
}

type env struct {
	t      *testing.T
	db     *pgxpool.Pool // el superusuario del esquema de la prueba
	q      *store.Queries
	svc    *onboarding.Service
	jd     *jigdEnv
	org    store.Organization
	owner  store.User
	reader store.User
	ctx    context.Context
}

func (e *env) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.7"}
}

// visto es el id que la pantalla de borrar manda con la confirmación: el que jighub registró y, si aún no tiene, el que da jig.
func (e *env) visto(p store.Project) string {
	e.t.Helper()
	if p.JigdProjectID != nil {
		return *p.JigdProjectID
	}
	info, err := e.jd.client.ProjectInfo(e.ctx, p.JigdProject)
	if err != nil {
		e.t.Fatal(err)
	}
	return info.ProjectID
}

// envSlots limita a tres las pruebas con jigd y base propios que corren a la vez.
var envSlots = make(chan struct{}, 3)

// newEnv marca la prueba como paralela: cada una tiene su jigd (hogar temporal) y su esquema de PostgreSQL.
func newEnv(t *testing.T) *env {
	t.Helper()
	t.Parallel()
	envSlots <- struct{}{}
	t.Cleanup(func() { <-envSlots })
	return buildEnv(t)
}

// buildEnv es newEnv sin marcar la prueba como paralela: para la que cambia algo de todo el proceso.
func buildEnv(t *testing.T) *env {
	t.Helper()
	jd := startJigd(t)
	ctx := context.Background()
	admin0 := dbtest.Pool(t)
	pool := dbtest.CloudPool(t, admin0)
	ctx = rls.Maintenance(ctx, "prueba")
	q := store.New(pool)
	az := authz.New(q)
	acc := accounts.New(pool, az)
	e := &env{t: t, db: admin0, q: q, jd: jd, ctx: ctx}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	admin := mk("admin")
	if err := q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	admin, _ = q.GetUser(ctx, admin.ID)
	var err error
	if e.org, err = acc.CreateOrg(ctx, e.caller(admin), "acme", "Acme", false); err != nil {
		t.Fatal(err)
	}
	e.owner, e.reader = mk("dueno"), mk("lector")
	if err := acc.AddMember(ctx, e.caller(admin), e.org, "dueno", authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := acc.AnswerOwnership(ctx, e.caller(e.owner), e.org, true); err != nil {
		t.Fatal(err)
	}
	if err := acc.AddMember(ctx, e.caller(admin), e.org, "lector", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	work, _ := os.MkdirTemp("", "jhw")
	t.Cleanup(func() { os.RemoveAll(work) })
	e.svc = &onboarding.Service{Pool: pool, Q: q, Authz: az, JD: jd.client, Policy: onboarding.Policy{AllowHTTP: true, AllowPrivate: true},
		WorkDir: work, MasterKey: master, MaxRepoBytes: 1 << 30}
	return e
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"demo", "mi-proyecto", "a.b_c-1", "x"} {
		if _, err := onboarding.ValidateName(ok); err != nil {
			t.Errorf("%q debía valer: %v", ok, err)
		}
	}
	for bad, want := range map[string]string{"": "Falta", "a:b": "«:»", ".oculto": "punto", "con espacio": "letras", "ñandú": "letras", strings.Repeat("a", 62): "hasta 61", "-x": "empieza"} {
		_, err := onboarding.ValidateName(bad)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, se esperaba que dijera %q", bad, err, want)
		}
	}
	if got := onboarding.Suggest("  Mi Proyecto Ñandú!! "); got != "mi-proyecto-nandu" {
		t.Errorf("Suggest = %q", got)
	}
	if got := onboarding.JigdName(true, "acme", "web"); got != "acme.web" {
		t.Errorf("nombre en la nube = %q", got)
	}
}

func TestPolicy(t *testing.T) {
	pub := onboarding.Policy{Lookup: func(_ context.Context, host string) ([]net_IP, error) {
		if host == "interno.example" {
			return []net_IP{{10, 1, 2, 3}}, nil
		}
		return []net_IP{{140, 82, 112, 3}}, nil
	}}
	ok := []string{"https://github.com/acme/web", "https://gitlab.com/g/s/p.git", "https://github.com/acme/web/"}
	for _, u := range ok {
		if _, err := pub.Check(context.Background(), u); err != nil {
			t.Errorf("%s debía valer: %v", u, err)
		}
	}
	bad := map[string]string{
		"http://github.com/a/b":          "https",
		"git@github.com:a/b.git":         "https",
		"ssh://git@github.com/a/b":       "https",
		"file:///etc/passwd":             "https",
		"https://user:pw@github.com/a/b": "usuario ni contraseña",
		"https://github.com/":            "Falta el repositorio",
		"https://github.com/a/b?x=1":     "«?»",
		"https://interno.example/a/b":    "red interna",
		"https://127.0.0.1/a/b":          "red interna",
		"https://[::1]/a/b":              "red interna",
		"https://169.254.169.254/latest": "red interna",
		"":                               "Falta la dirección",
	}
	for u, want := range bad {
		if _, err := pub.Check(context.Background(), u); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, se esperaba %q", u, err, want)
		}
	}
	if !onboarding.ValidBranch("feature/x-1") || onboarding.ValidBranch("--upload-pack=x") || onboarding.ValidBranch("a..b") {
		t.Error("ValidBranch")
	}
}

// El título de un proyecto, al crearlo, no imita a un nombre reservado (D56).
func TestTituloQueImita(t *testing.T) {
	e := newEnv(t)
	const spoof = "\u0430\u0440\u0456" // «api» entero en cirílico
	_, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "disfraz", Title: spoof, Visibility: authz.VisPrivate})
	if accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("crear: %v", err)
	}
}

func TestCreateProject(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	p, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "demo", Title: "Demo", Description: "Un proyecto de prueba", Visibility: authz.VisPrivate,
		Initial: onboarding.Initial{Readme: true, License: "mit", Gitignore: true, JigToml: true, Template: "go", Holder: "Acme"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Slug != "demo" || p.JigdProject != "demo" || p.Visibility != authz.VisPrivate {
		t.Fatalf("proyecto: %+v", p)
	}
	if role, _ := e.svc.Authz.ProjectRole(ctx, authz.ActorOf(e.owner), authz.ProjectRes(p)); role != authz.RoleOwner {
		t.Errorf("quien lo crea debía ser dueño, es %q", role)
	}
	// Los archivos iniciales están en jig como @1, y el jig.toml es uno que jig entiende (jig start lo lee).
	var cat struct {
		Tx uint64 `json:"tx"`
	}
	_ = cat
	for _, f := range []string{"README.md", "LICENSE", ".gitignore", "jig.toml"} {
		var out map[string]any
		if err := e.jd.client.Call(ctx, "cat", map[string]any{"project": "demo", "path": f, "inline": true}, &out); err != nil {
			t.Errorf("%s no está en @1: %v", f, err)
		}
	}
	// Errores claros.
	if _, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "demo", Visibility: authz.VisPrivate}); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("nombre repetido: %v", err)
	}
	if _, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "a:b", Visibility: authz.VisPrivate}); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("nombre con dos puntos: %v", err)
	}
	if _, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "otro", Visibility: "secreto"}); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("visibilidad: %v", err)
	}
	if _, err := e.svc.Create(ctx, e.caller(e.reader), onboarding.NewProject{Org: e.org, Name: "otro", Visibility: authz.VisPrivate}); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector no crea proyectos: %v", err)
	}
	// Un nombre que existe en jigd pero no en jighub no se toma: el proyecto nace en jig con otro, sin decir nada.
	if _, err := e.jd.client.ProjectCreate(ctx, "solo-en-jigd", map[string]string{"a.txt": "a\n"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if p, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "solo-en-jigd", Visibility: authz.VisPrivate}); err != nil || p.Slug != "solo-en-jigd" || p.JigdProject == "solo-en-jigd" {
		t.Errorf("nombre solo en jigd: %+v %v", p, err)
	}
	// Sin ningún archivo inicial jig admite el proyecto vacío.
	if _, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "vacio", Visibility: authz.VisPublic}); err != nil {
		t.Errorf("proyecto vacío: %v", err)
	}
}

func TestJigTomlPerTemplate(t *testing.T) {
	e := newEnv(t)
	for _, tpl := range onboarding.Templates {
		name := "plantilla-" + tpl.ID
		if _, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: name, Visibility: authz.VisPrivate,
			Initial: onboarding.Initial{Readme: true, Gitignore: true, JigToml: true, Template: tpl.ID}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// Cada creación de arriba pasó por `project_create`, que rechaza un jig.toml que jig no entienda.
	if _, err := e.jd.srv.Request("project_create", map[string]any{"project": "roto", "files": []map[string]any{{"path": "jig.toml", "content": "[verify\n"}}}); err == nil || !strings.Contains(err.Error(), "jig.toml") {
		t.Errorf("un jig.toml inválido se crea: %v", err)
	}
}

func TestArchiveAndDelete(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	p, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "viejo", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		t.Fatal(err)
	}
	seen := e.visto(p)
	// Un lector no archiva ni borra.
	if _, err := e.svc.Archive(ctx, e.caller(e.reader), p, true); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("lector archiva: %v", err)
	}
	if _, err := e.svc.Delete(ctx, e.caller(e.reader), p, "viejo", seen); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("lector borra: %v", err)
	}
	a, err := e.svc.Archive(ctx, e.caller(e.owner), p, true)
	if err != nil || !a.ArchivedAt.Valid || a.ArchivedBy == nil {
		t.Fatalf("archivar: %+v %v", a, err)
	}
	if _, err := e.svc.Archive(ctx, e.caller(e.owner), a, true); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("archivar dos veces: %v", err)
	}
	if b, err := e.svc.Archive(ctx, e.caller(e.owner), a, false); err != nil || b.ArchivedAt.Valid {
		t.Fatalf("reabrir: %+v %v", b, err)
	}
	// Ser dueño del proyecto no basta para borrarlo: lo decide un dueño de la organización.
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: p.ID, UserID: &e.reader.ID, Role: string(authz.RoleOwner), CreatedBy: &e.owner.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Delete(ctx, e.caller(e.reader), p, "viejo", seen); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("el dueño del proyecto, sin serlo de la organización, borra: %v", err)
	}
	if _, err := e.svc.Delete(ctx, e.caller(e.owner), p, "otro", seen); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("confirmación equivocada: %v", err)
	}
	// Otra organización, de la que quien pide no es dueño, tiene registrado el mismo proyecto de jig.
	ajena, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "ajena", Name: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	copia, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: ajena.ID, Slug: "viejo", Name: "viejo", JigdProject: "viejo", Visibility: authz.VisPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Delete(ctx, e.caller(e.owner), p, "viejo", seen); accounts.KindOf(err) != accounts.KindConflict || !strings.Contains(err.Error(), "Otra organización") {
		t.Errorf("borrar lo que otra organización también tiene: %v", err)
	}
	if _, err := e.svc.Pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, copia.ID); err != nil {
		t.Fatal(err)
	}
	// Borra en jig y en jighub, y dice dónde quedó el respaldo.
	var swept []uuid.UUID
	e.svc.RemoveFiles = func(id uuid.UUID) { swept = append(swept, id) }
	defer func() {
		if len(swept) != 1 || swept[0] != p.ID {
			t.Errorf("los archivos en disco del proyecto borrado: %v", swept)
		}
	}()
	res, err := e.svc.Delete(ctx, e.caller(e.owner), p, "viejo", seen)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Backup.Confirmed() { // un jig anterior manda la ruta
		if _, err := os.Stat(res.Backup.Raw); res.Backup.Raw == "" || err != nil {
			t.Errorf("respaldo %q: %v", res.Backup.Raw, err)
		}
	}
	if _, err := e.q.GetProjectByID(ctx, p.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("el proyecto debía haberse borrado: %v", err)
	}
	if names, _ := e.jd.client.Projects(ctx); contains(names, "viejo") {
		t.Errorf("sigue en jigd (%v)", names)
	}
	var audited string
	if err := e.svc.Pool.QueryRow(ctx, `SELECT detail->>'respaldo' FROM audit_events WHERE action = 'project.deleted'`).Scan(&audited); err != nil || audited != res.Backup.String() {
		t.Errorf("auditoría: %q %v", audited, err)
	}
	// El nombre queda libre.
	if _, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "viejo", Visibility: authz.VisPrivate}); err != nil {
		t.Errorf("recrear con el nombre de un borrado: %v", err)
	}
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func TestFirstSteps(t *testing.T) {
	g := onboarding.FirstSteps("mi-proyecto", onboarding.LangGo, false)
	var cmds []string
	for _, s := range append(append([]onboarding.Step{}, g.Work...), g.Git...) {
		cmds = append(cmds, s.Command)
	}
	all := strings.Join(cmds, "\n")
	for _, want := range []string{`jig start "describe la tarea" --project mi-proyecto`, `jig land "por qué lo haces"`, "git clone jig::mi-proyecto", "git push origin main", "ln -s ~/.jig/bin/jig /usr/local/bin/git-remote-jig"} {
		if !strings.Contains(all, want) {
			t.Errorf("faltó %q", want)
		}
	}
	if g.Config == nil || !strings.Contains(g.Config.Content, `check = "go build ./... && go vet ./..."`) {
		t.Errorf("config sugerida: %+v", g.Config)
	}
	if onboarding.FirstSteps("x", onboarding.LangGo, true).Config != nil {
		t.Error("con jig.toml no se sugiere otro")
	}
}

func TestPushSteps(t *testing.T) {
	steps := onboarding.PushSteps("https://jigd.ejemplo.com", "luz.web")
	if got, want := steps[0].Command, "jig push https://jigd.ejemplo.com luz.web --dry-run"; got != want {
		t.Errorf("ensayo: %q", got)
	}
	if got, want := steps[1].Command, "jig push https://jigd.ejemplo.com luz.web --confirm ID"; got != want {
		t.Errorf("subida: %q", got)
	}
}

func TestDetectLangAndLicenses(t *testing.T) {
	if onboarding.DetectLang([]string{"README.md", "Cargo.toml"}) != onboarding.LangRust || onboarding.DetectLang([]string{"x"}) != onboarding.LangOther {
		t.Error("DetectLang")
	}
	for _, l := range onboarding.Licenses {
		txt := onboarding.LicenseText(l.ID, "Acme", 2026)
		if (l.ID == "") != (txt == "") || (l.ID != "" && !strings.Contains(txt, "Acme")) {
			t.Errorf("licencia %q", l.ID)
		}
	}
}

type net_IP = net.IP

// conID es un jigd que da el id de cada proyecto y lo comprueba, como uno con `expect_project_id`.
type conID struct {
	onboarding.Jigd
	id      string
	refuse  string // detalles de un ProjectMismatch al borrar ("": borra)
	deletes int
}

func (j *conID) ProjectInfo(ctx context.Context, project string) (jigd.Info, error) {
	info, err := j.Jigd.ProjectInfo(ctx, project)
	if err == nil {
		info.ProjectID = j.id
	}
	return info, err
}

func (j *conID) ExpectProject(ctx context.Context, id string) (context.Context, error) {
	if id == "" {
		return ctx, jigd.ErrNoExpectedID
	}
	return ctx, nil
}

func (j *conID) ProjectDelete(ctx context.Context, project, confirm, agent string) (jigd.Deleted, error) {
	j.deletes++
	if j.refuse != "" {
		return jigd.Deleted{}, &jigd.Error{Op: "project_delete", Code: "ProjectMismatch", Details: json.RawMessage(j.refuse)}
	}
	return j.Jigd.ProjectDelete(ctx, project, confirm, agent)
}

// Se borra lo que el dueño vio al confirmar: ni otro proyecto con el mismo nombre ni una petición que no dice cuál.
func TestBorrarSoloElProyectoQueSeVio(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	p, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "visto", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		t.Fatal(err)
	}
	jd := &conID{Jigd: e.svc.JD, id: "id-de-ahora"}
	if p.JigdProjectID != nil {
		jd.id = *p.JigdProjectID
	}
	e.svc.JD = jd
	borrar := func(seen string) error {
		_, err := e.svc.Delete(ctx, e.caller(e.owner), p, "visto", seen)
		return err
	}
	sigue := func(caso string) {
		t.Helper()
		if _, err := e.q.GetProjectByID(ctx, p.ID); err != nil {
			t.Fatalf("%s: jighub lo borró: %v", caso, err)
		}
		if _, err := jd.Jigd.ProjectInfo(ctx, "visto"); err != nil {
			t.Fatalf("%s: jig lo borró: %v", caso, err)
		}
	}
	if err := borrar("id-de-otro"); accounts.KindOf(err) != accounts.KindConflict || !strings.Contains(err.Error(), "otro proyecto con el nombre «visto»") {
		t.Errorf("id de otro: %v", err)
	}
	sigue("id de otro")
	if err := borrar(""); accounts.KindOf(err) != accounts.KindConflict || !strings.Contains(err.Error(), "no dice qué proyecto viste") {
		t.Errorf("sin id: %v", err)
	}
	sigue("sin id")
	if jd.deletes != 0 {
		t.Fatalf("se pidió borrar a jig %d veces", jd.deletes)
	}
	// El nombre cambia de manos entre la comprobación y el borrado: jig se niega y jighub no toca nada.
	jd.refuse = `{"expected":"x","actual":"id-de-otro"}`
	if err := borrar(jd.id); accounts.KindOf(err) != accounts.KindConflict || !strings.Contains(err.Error(), "otro proyecto") {
		t.Errorf("jig se niega: %v", err)
	}
	sigue("jig se niega")
	jd.refuse = ""
	if err := borrar(jd.id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.GetProjectByID(ctx, p.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("con el id visto debía borrarse: %v", err)
	}
}
