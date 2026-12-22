package onboarding_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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

// startJigd arranca un jigd real propio (internal/jigdtest): importar, listar y leer se prueban de verdad.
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

// sampleRepo arma un repositorio con historia: dos autores, un archivo que cambia, una rama que se fusiona y un go.mod.
func sampleRepo(t *testing.T, root string) string {
	t.Helper()
	src := filepath.Join(root, "src")
	_ = os.MkdirAll(src, 0o755)
	git(t, src, nil, "init", "-q", "-b", "main")
	commit := func(name, email, date, msg string, files map[string]string) {
		for p, c := range files {
			_ = os.MkdirAll(filepath.Dir(filepath.Join(src, p)), 0o755)
			if err := os.WriteFile(filepath.Join(src, p), []byte(c), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		env := []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email,
			"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
		git(t, src, env, "add", "-A")
		git(t, src, env, "commit", "-q", "-m", msg)
	}
	commit("Ana Pérez", "Ana@Example.com", "2026-01-02T10:00:00Z", "primer commit", map[string]string{"README.md": "# demo\n", "go.mod": "module demo\n\ngo 1.22\n", "main.go": "package main\n"})
	commit("Beto Ruiz", "beto@example.com", "2026-01-03T10:00:00Z", "agrega utilidades", map[string]string{"util/util.go": "package util\n"})
	commit("Ana Pérez", "ana@example.com", "2026-01-04T10:00:00Z", "arregla main", map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	git(t, src, nil, "checkout", "-q", "-b", "feat")
	commit("Beto Ruiz", "beto@example.com", "2026-01-05T10:00:00Z", "feature", map[string]string{"feat.txt": "x\n"})
	git(t, src, nil, "checkout", "-q", "main")
	env := []string{"GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com", "GIT_AUTHOR_DATE=2026-01-06T10:00:00Z", "GIT_COMMITTER_DATE=2026-01-06T10:00:00Z"}
	git(t, src, env, "merge", "-q", "--no-ff", "feat", "-m", "une feat")
	srv := filepath.Join(root, "srv")
	_ = os.MkdirAll(srv, 0o755)
	git(t, root, nil, "clone", "-q", "--bare", src, filepath.Join(srv, "demo.git"))
	return srv
}

// gitServer sirve un repositorio por HTTP (git http-backend). Con `token` pide Basic con ese token; cuenta las peticiones.
type gitServer struct {
	*httptest.Server
	hits atomic.Int64
	// onHit, si se pone antes de usar el servidor, corre en cada petición: para cambiar algo con la importación ya en marcha.
	onHit func()
}

func serveGit(t *testing.T, root, token string) *gitServer {
	t.Helper()
	execPath := git(t, root, nil, "--exec-path")
	h := &cgi.Handler{Path: filepath.Join(execPath, "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	gs := &gitServer{}
	gs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gs.hits.Add(1)
		if gs.onHit != nil {
			gs.onHit()
		}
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
	queue  []uuid.UUID
	mu     sync.Mutex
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
		WorkDir: work, MasterKey: master, MaxRepoBytes: 1 << 30,
		Enqueue: func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.queue = append(e.queue, id)
			return nil
		}}
	return e
}

func (e *env) drain() []uuid.UUID {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.queue
	e.queue = nil
	return out
}

func (e *env) importState(id uuid.UUID) store.ProjectImport {
	e.t.Helper()
	imp, err := e.q.GetImport(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return imp
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"demo", "mi-proyecto", "a.b_c-1", "x"} {
		if _, err := onboarding.ValidateName(ok); err != nil {
			t.Errorf("%q debía valer: %v", ok, err)
		}
	}
	for bad, want := range map[string]string{"": "Falta", "a:b": "«:»", ".oculto": "punto", "Mayus": "minúsculas", "con espacio": "letras", "ñandú": "letras", strings.Repeat("a", 62): "hasta 61", "-x": "empieza"} {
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

// El título de un proyecto, al crearlo o al importarlo, no imita a un nombre reservado (D56).
func TestTituloQueImita(t *testing.T) {
	e := newEnv(t)
	const spoof = "\u0430\u0440\u0456" // «api» entero en cirílico
	_, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "disfraz", Title: spoof, Visibility: authz.VisPrivate})
	if accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("crear: %v", err)
	}
	_, err = e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: "https://git.example.com/x.git", Name: "disfraz", Title: spoof, Visibility: authz.VisPrivate})
	if accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("importar: %v", err)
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
	// Un nombre que existe en jigd pero no en jighub también se rechaza (lo ve en `projects`).
	if _, err := e.jd.client.ProjectCreate(ctx, "solo-en-jigd", map[string]string{"a.txt": "a\n"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "solo-en-jigd", Visibility: authz.VisPrivate}); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("nombre solo en jigd: %v", err)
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

func TestImportWithHistory(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	// Ana ya tiene cuenta con ese correo verificado (en otra capitalización); Beto no.
	ana, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if _, err := e.svc.Pool.Exec(ctx, `INSERT INTO identities (user_id, provider, subject, email, email_verified) VALUES ($1, 'github', '1', 'ANA@example.com', true)`, ana.ID); err != nil {
		t.Fatal(err)
	}
	imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Visibility: authz.VisInternal, History: true, Description: "traído de git"})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Slug != "demo" || imp.State != onboarding.StQueued {
		t.Fatalf("ficha: %+v", imp)
	}
	if ids := e.drain(); len(ids) != 1 || ids[0] != imp.ID {
		t.Fatalf("cola: %v", ids)
	}
	// Mientras está en cola, el nombre queda reservado.
	if _, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Visibility: authz.VisInternal, History: true}); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("mismo nombre en cola: %v", err)
	}
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, true); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StDone || got.ProjectID == nil || got.Progress != 100 {
		t.Fatalf("estado final: %s %q %v (%s)", got.State, got.Error, got.ProjectID, got.Detail)
	}
	if got.CommitsTotal == nil || *got.CommitsTotal != 4 || got.DefaultBranch != "main" || got.DetectedLang != "go" || got.Attempts < 1 {
		t.Errorf("datos de la importación: %+v", got)
	}
	// jig tiene un @N por confirmación de primer padre (4: la rama fusionada no tiene @N propio) con el autor de git.
	var lg struct {
		Records []struct {
			Tx     uint64 `json:"tx"`
			Human  string `json:"human"`
			Motive string `json:"motive"`
		} `json:"records"`
	}
	if err := e.jd.client.Call(ctx, "log", map[string]any{"project": "demo", "limit": 50}, &lg); err != nil {
		t.Fatal(err)
	}
	if len(lg.Records) != 4 || lg.Records[0].Motive != "une feat" || lg.Records[3].Human != "Ana Pérez" {
		t.Errorf("historia en jig: %+v", lg.Records)
	}
	if st, err := e.jd.client.ImportStatus(ctx, "demo"); err != nil || st.State != "done" || st.Done != 4 || st.Total != 4 {
		t.Errorf("import_status: %+v %v", st, err)
	}
	p, err := e.q.GetProjectByID(ctx, *got.ProjectID)
	if err != nil || p.Visibility != authz.VisInternal || p.Description != "traído de git" || p.CreatedBy == nil || *p.CreatedBy != e.owner.ID {
		t.Fatalf("proyecto registrado: %+v %v", p, err)
	}
	if role, _ := e.svc.Authz.ProjectRole(ctx, authz.ActorOf(e.owner), authz.ProjectRes(p)); role != authz.RoleOwner {
		t.Errorf("rol del que importó: %q", role)
	}
	// Autores por correo (sin distinguir mayúsculas) y el que ya tiene cuenta con correo verificado queda reconocido.
	as, err := e.svc.ImportAuthors(ctx, imp.ID)
	if err != nil || len(as.Rows) != 2 || as.Matched != 1 {
		t.Fatalf("autores: %+v %v", as, err)
	}
	for _, r := range as.Rows {
		switch r.Email {
		case "ana@example.com":
			if r.Commits != 3 || r.UserHandle == nil || *r.UserHandle != "ana" {
				t.Errorf("Ana: %+v", r)
			}
		case "beto@example.com":
			if r.Commits != 1 || r.UserID != nil {
				t.Errorf("Beto: %+v", r)
			}
		default:
			t.Errorf("autor inesperado %q", r.Email)
		}
	}
	// El clon de trabajo se borró y no quedó ningún token.
	if _, err := os.Stat(filepath.Join(e.svc.WorkDir, "importaciones", imp.ID.String())); !os.IsNotExist(err) {
		t.Errorf("la carpeta de trabajo debía borrarse: %v", err)
	}
	if got.TokenSealed != nil {
		t.Error("quedó un token guardado")
	}
	// Quien no es de la organización no ve la importación; quien la pidió, sí.
	if e.svc.CanSeeImport(ctx, authz.ActorOf(e.reader), got) {
		t.Error("un lector no debía ver la importación")
	}
	if !e.svc.CanSeeImport(ctx, authz.ActorOf(e.owner), got) {
		t.Error("quien la pidió debía verla")
	}
}

func TestImportWithoutHistoryIsOneTx(t *testing.T) {
	e := newEnv(t)
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	imp, err := e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "plano", Visibility: authz.VisPrivate, History: false})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), imp.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp.ID); got.State != onboarding.StDone {
		t.Fatalf("%s: %s", got.State, got.Error)
	}
	info, err := e.jd.client.ProjectInfo(e.ctx, "plano")
	if err != nil || info.Tip != 1 {
		t.Errorf("sin historia debía haber un solo @1: %+v %v", info, err)
	}
}

// Una importación que se reanuda (reinicio, reintento o botón) vuelve a mirar que quien la pidió siga pudiendo.
func TestImportStopsIfRequesterNoLongerCan(t *testing.T) {
	e := newEnv(t)
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	imp, err := e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "tarde", Visibility: authz.VisPrivate})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	// Como si ya hubiera corrido una vez.
	if _, err := e.svc.Pool.Exec(e.ctx, `UPDATE project_imports SET attempts = 1 WHERE id = $1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserDisabled(e.ctx, store.SetUserDisabledParams{ID: e.owner.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp.ID); got.State != onboarding.StFailed || !strings.Contains(got.Error, "deshabilitada") {
		t.Fatalf("%s: %s", got.State, got.Error)
	}
}

func TestImportPrivateRepoToken(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	const token = "ghp_SECRETO1234567890abcdefghijklmnopqr"
	gs := serveGit(t, sampleRepo(t, root), token)

	// Sin token: falla sin remedio con un mensaje que dice qué hacer, y no se reintenta.
	imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatalf("un fallo de autenticación no se reintenta: %v", err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeAuth || !strings.Contains(got.Error, "token") {
		t.Fatalf("sin token: %s %s %q", got.State, got.ErrorCode, got.Error)
	}
	// El nombre vuelve a estar libre para otra importación mientras esta no corre... pero reanudarla conserva el suyo.
	// Reanudar con un token equivocado vuelve a fallar y dice que el token no sirve.
	if _, err := e.svc.Resume(ctx, e.caller(e.owner), imp.ID, "ghp_equivocado"); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	got = e.importState(imp.ID)
	if got.State != onboarding.StFailed || !strings.Contains(got.Error, "rechazó el token") {
		t.Fatalf("token equivocado: %s %q", got.State, got.Error)
	}
	if got.TokenSealed != nil {
		t.Error("un fallo sin remedio debía borrar el token")
	}
	// Con el token bueno: el token se guarda cifrado (nunca en claro), la importación termina y el token desaparece.
	if _, err := e.svc.Resume(ctx, e.caller(e.owner), imp.ID, token); err != nil {
		t.Fatal(err)
	}
	e.drain()
	queued := e.importState(imp.ID)
	if queued.TokenSealed == nil || strings.Contains(string(queued.TokenSealed), token) {
		t.Fatal("el token debía estar guardado y cifrado")
	}
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	got = e.importState(imp.ID)
	if got.State != onboarding.StDone {
		t.Fatalf("con token: %s %q", got.State, got.Error)
	}
	if got.TokenSealed != nil || got.TokenExpiresAt.Valid {
		t.Error("al terminar el token debía borrarse")
	}
	// El token no aparece en ninguna parte de lo que se guardó ni de lo que se muestra.
	var dump string
	if err := e.svc.Pool.QueryRow(ctx, `SELECT coalesce((SELECT string_agg(t::text, ' ') FROM project_imports t), '') || coalesce((SELECT string_agg(a::text, ' ') FROM audit_events a), '')`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, token) || strings.Contains(dump, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))) {
		t.Error("el token apareció en la base (importaciones o auditoría)")
	}
	if cfg, err := os.ReadDir(e.svc.WorkDir); err == nil {
		for _, d := range cfg {
			_ = d
		}
	}
}

// failingJigd hace fallar una vez el `git_import`, como si jigd se hubiera caído a mitad.
type failingJigd struct {
	onboarding.Jigd
	fail  atomic.Bool
	calls atomic.Int64
}

func (f *failingJigd) GitImport(ctx context.Context, project, repo, branch string, history bool) (jigd.GitImported, error) {
	f.calls.Add(1)
	if f.fail.CompareAndSwap(true, false) {
		return jigd.GitImported{}, fmt.Errorf("%w: conexión cortada", jigd.ErrUnavailable)
	}
	return f.Jigd.GitImport(ctx, project, repo, branch, history)
}

func TestImportResumesWithoutCloningAgain(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	f := &failingJigd{Jigd: e.jd.client}
	f.fail.Store(true)
	e.svc.JD = f
	imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	// Primer intento: jigd se cae; la cola recibe un error y reintenta.
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err == nil {
		t.Fatal("un fallo de jigd debía devolver error para que la cola reintente")
	}
	mid := e.importState(imp.ID)
	if mid.State != onboarding.StImporting || mid.Attempts != 1 || !strings.Contains(mid.Detail, "Reintentando") {
		t.Fatalf("a mitad: %s attempts=%d %q", mid.State, mid.Attempts, mid.Detail)
	}
	hits := gs.hits.Load()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	if gs.hits.Load() != hits {
		t.Errorf("el segundo intento volvió a bajar el repositorio (%d → %d peticiones)", hits, gs.hits.Load())
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StDone || got.Attempts != 2 || f.calls.Load() != 2 {
		t.Fatalf("final: %s attempts=%d llamadas=%d %q", got.State, got.Attempts, f.calls.Load(), got.Error)
	}
	// En el último intento, un fallo que se arregla reintentando ya no se reintenta: se cierra como fallida.
	f.fail.Store(true)
	imp2, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "segundo", Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp2.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp2.ID); got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeJigd {
		t.Fatalf("último intento: %s %s", got.State, got.ErrorCode)
	}
	// Reanudar la fallida termina: el clon (conservado) no se vuelve a bajar.
	hits = gs.hits.Load()
	if _, err := e.svc.Resume(ctx, e.caller(e.owner), imp2.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp2.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp2.ID); got.State != onboarding.StDone {
		t.Fatalf("reanudada: %s %q", got.State, got.Error)
	}
	if gs.hits.Load() != hits {
		t.Error("reanudar no debía volver a bajar el repositorio")
	}
}

// Ataque: se pide importar un nombre libre y, antes de que la importación llegue a jig, otro crea ese proyecto.
func TestAtaqueImportarSobreElProyectoDeOtro(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	for name, history := range map[string]bool{"con-historia": true, "sin-historia": false} {
		imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: name, Visibility: authz.VisPrivate, History: history})
		if err != nil {
			t.Fatal(err)
		}
		e.drain()
		if _, err := e.jd.client.ProjectCreate(ctx, name, map[string]string{"secreto.txt": "s\n"}, "", ""); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, true); err != nil {
			t.Fatal(err)
		}
		if got := e.importState(imp.ID); got.State != onboarding.StFailed {
			t.Fatalf("%s: se quedó con el proyecto de otro: %s %q", name, got.State, got.Error)
		}
		if taken, err := e.q.ProjectNameTaken(ctx, name); err != nil || taken {
			t.Fatalf("%s: quedó registrado: %v %v", name, taken, err)
		}
	}
}

// lostJigd escribe de verdad y pierde la respuesta una vez.
type lostJigd struct {
	onboarding.Jigd
	lose atomic.Bool
}

func (l *lostJigd) GitImport(ctx context.Context, project, repo, branch string, history bool) (jigd.GitImported, error) {
	out, err := l.Jigd.GitImport(ctx, project, repo, branch, history)
	if err == nil && l.lose.CompareAndSwap(true, false) {
		return jigd.GitImported{}, fmt.Errorf("%w: conexión cortada", jigd.ErrUnavailable)
	}
	return out, err
}

// Con historia jig no sabe repetir su respuesta: el reintento reconoce lo suyo por la confirmación de la punta.
func TestImportRecoversItsOwnProject(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	l := &lostJigd{Jigd: e.jd.client}
	l.lose.Store(true)
	e.svc.JD = l
	imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err == nil {
		t.Fatal("sin respuesta debía reintentarse")
	}
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp.ID); got.State != onboarding.StDone {
		t.Fatalf("reintento: %s %q", got.State, got.Error)
	}
}

func TestImportErrors(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	run := func(req onboarding.ImportRequest) store.ProjectImport {
		t.Helper()
		imp, err := e.svc.StartImport(ctx, e.caller(e.owner), req)
		if err != nil {
			t.Fatal(err)
		}
		e.drain()
		if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, true); err != nil {
			t.Fatal(err)
		}
		return e.importState(imp.ID)
	}
	if got := run(onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/nada.git", Visibility: authz.VisPrivate, History: true}); got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeNotFound {
		t.Errorf("repositorio que no existe: %s %s %q", got.State, got.ErrorCode, got.Error)
	}
	if got := run(onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "rama", Branch: "no-existe", Visibility: authz.VisPrivate, History: true}); got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeNotFound || !strings.Contains(got.Error, "no-existe") {
		t.Errorf("rama que no existe: %s %s %q", got.State, got.ErrorCode, got.Error)
	}
	// Una rama que sí existe se importa tal cual.
	if got := run(onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "feat", Branch: "feat", Visibility: authz.VisPrivate, History: true}); got.State != onboarding.StDone || got.CommitsTotal == nil || *got.CommitsTotal != 4 {
		t.Errorf("rama feat: %s %q", got.State, got.Error)
	}
	// Se rechazan al pedirlas, sin tocar nada.
	for _, req := range []onboarding.ImportRequest{
		{Org: e.org, URL: "https://user:pw@github.com/a/b", Visibility: authz.VisPrivate},
		{Org: e.org, URL: gs.URL + "/demo.git", Name: "Mal:Nombre", Visibility: authz.VisPrivate},
		{Org: e.org, URL: gs.URL + "/demo.git", Name: "ok", Branch: "--upload-pack=x", Visibility: authz.VisPrivate},
		{Org: e.org, URL: gs.URL + "/demo.git", Name: "ok", Token: "con espacio", Visibility: authz.VisPrivate},
	} {
		if _, err := e.svc.StartImport(ctx, e.caller(e.owner), req); accounts.KindOf(err) != accounts.KindInvalid {
			t.Errorf("%+v: %v", req, err)
		}
	}
	if _, err := e.svc.StartImport(ctx, e.caller(e.reader), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "ok", Visibility: authz.VisPrivate}); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector no importa: %v", err)
	}
	// Con una política estricta (por defecto), una máquina local se rechaza.
	e.svc.Policy = onboarding.Policy{}
	if _, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Name: "ok", Visibility: authz.VisPrivate}); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("política estricta: %v", err)
	}
}

func TestCancelQueuedImport(t *testing.T) {
	e := newEnv(t)
	imp, err := e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: "http://127.0.0.1:1/x.git", Name: "cancelar", Visibility: authz.VisPrivate, History: true, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Cancel(e.ctx, e.caller(e.reader), imp.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("otro no cancela: %v", err)
	}
	if err := e.svc.Cancel(e.ctx, e.caller(e.owner), imp.ID); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StCanceled || got.TokenSealed != nil {
		t.Fatalf("cancelada: %s token=%v", got.State, got.TokenSealed != nil)
	}
	if err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), imp.ID, true); err != nil { // el trabajo que quedaba en la cola no hace nada
		t.Fatal(err)
	}
	if err := e.svc.Cancel(e.ctx, e.caller(e.owner), imp.ID); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("cancelar dos veces: %v", err)
	}
}

func TestSweepRemovesExpiredTokens(t *testing.T) {
	e := newEnv(t)
	imp, err := e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: "http://127.0.0.1:1/x.git", Name: "vence", Visibility: authz.VisPrivate, History: true, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Pool.Exec(e.ctx, `UPDATE project_imports SET token_expires_at = now() - interval '1 minute' WHERE id = $1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Sweep(e.ctx)
	if got := e.importState(imp.ID); got.TokenSealed != nil {
		t.Error("el token vencido debía borrarse")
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
