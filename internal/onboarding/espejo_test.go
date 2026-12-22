package onboarding_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Espejo entrante (docs/ESPEJO-ENTRANTE.md): se prueba contra un jigd real de hogar temporal y un repositorio servido por
// git http-backend al que se le añaden confirmaciones entre sincronizaciones.

type mirrorEnv struct {
	*env
	root    string
	queued  []uuid.UUID
	project store.Project
}

func (m *mirrorEnv) author(date string) []string {
	return []string{"GIT_AUTHOR_NAME=Ana Pérez", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana Pérez", "GIT_COMMITTER_EMAIL=ana@example.com",
		"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
}

// linearRepo arma un origen con dos confirmaciones y sin fusiones; devuelve la carpeta que sirve git http-backend.
func (m *mirrorEnv) linearRepo() string {
	t := m.t
	src := filepath.Join(m.root, "src")
	_ = os.MkdirAll(src, 0o755)
	git(t, src, nil, "init", "-q", "-b", "main")
	for i, f := range []string{"README.md", "main.go"} {
		if err := os.WriteFile(filepath.Join(src, f), []byte(fmt.Sprintf("contenido %d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		date := fmt.Sprintf("2026-01-0%dT10:00:00Z", i+1)
		git(t, src, m.author(date), "add", "-A")
		git(t, src, m.author(date), "commit", "-q", "-m", "inicio "+f)
	}
	srv := filepath.Join(m.root, "srv")
	_ = os.MkdirAll(srv, 0o755)
	git(t, m.root, nil, "clone", "-q", "--bare", src, filepath.Join(srv, "demo.git"))
	return srv
}

// upstream añade una confirmación al origen y la publica en el repositorio que sirve git http-backend.
func (m *mirrorEnv) upstream(file, content, msg string) {
	t := m.t
	src := filepath.Join(m.root, "src")
	if err := os.WriteFile(filepath.Join(src, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 2, 1, 10, 0, int(time.Now().UnixNano()%50), 0, time.UTC).Format(time.RFC3339)
	git(t, src, m.author(date), "add", "-A")
	git(t, src, m.author(date), "commit", "-q", "-m", msg)
	git(t, src, nil, "push", "-q", filepath.Join(m.root, "srv", "demo.git"), "main")
}

func (m *mirrorEnv) upstreamHead() string {
	return git(m.t, filepath.Join(m.root, "src"), nil, "rev-parse", "main")
}

// importProject importa el origen con historia y deja el proyecto listo para espejar.
func (m *mirrorEnv) importProject(url string) {
	t := m.t
	imp, err := m.svc.StartImport(m.ctx, m.caller(m.owner), onboarding.ImportRequest{Org: m.org, URL: url, Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	m.drain()
	if err := m.svc.Run(rls.WithOrg(m.ctx, m.org.ID), imp.ID, true); err != nil {
		t.Fatal(err)
	}
	got := m.importState(imp.ID)
	if got.State != onboarding.StDone || got.ProjectID == nil {
		t.Fatalf("la importación no terminó: %s %s", got.State, got.Error)
	}
	if m.project, err = m.q.GetProjectByID(m.ctx, *got.ProjectID); err != nil {
		t.Fatal(err)
	}
}

func newMirrorEnv(t *testing.T) *mirrorEnv {
	t.Helper()
	m := &mirrorEnv{env: newEnv(t)}
	m.root, _ = os.MkdirTemp("", "jhm")
	t.Cleanup(func() { os.RemoveAll(m.root) })
	m.svc.EnqueueMirror = func(_ context.Context, _ pgx.Tx, id uuid.UUID, _ bool) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.queued = append(m.queued, id)
		return nil
	}
	return m
}

func (m *mirrorEnv) enable(url, token string) store.ProjectMirror {
	m.t.Helper()
	mir, err := m.svc.EnableMirror(m.ctx, m.caller(m.owner), onboarding.MirrorRequest{Project: m.project, URL: url, Branch: "main", Token: token})
	if err != nil {
		m.t.Fatal(err)
	}
	return mir
}

func (m *mirrorEnv) run(id uuid.UUID, final bool) error {
	return m.svc.RunMirror(rls.WithOrg(m.ctx, m.org.ID), id, false, final)
}

func (m *mirrorEnv) mirror(id uuid.UUID) store.ProjectMirror {
	m.t.Helper()
	mir, err := m.q.GetMirror(m.ctx, id)
	if err != nil {
		m.t.Fatal(err)
	}
	return mir
}

// records son los @N de jig, del más nuevo al más viejo.
func (m *mirrorEnv) records() []struct {
	Tx     uint64 `json:"tx"`
	Human  string `json:"human"`
	Motive string `json:"motive"`
} {
	m.t.Helper()
	var lg struct {
		Records []struct {
			Tx     uint64 `json:"tx"`
			Human  string `json:"human"`
			Motive string `json:"motive"`
		} `json:"records"`
	}
	if err := m.jd.client.Call(m.ctx, "log", map[string]any{"project": m.project.JigdProject, "limit": 200}, &lg); err != nil {
		m.t.Fatal(err)
	}
	return lg.Records
}

func (m *mirrorEnv) lastRun(id uuid.UUID) store.ProjectMirrorRun {
	m.t.Helper()
	runs, err := m.svc.MirrorRuns(m.ctx, id, 10)
	if err != nil || len(runs) == 0 {
		m.t.Fatalf("sin corridas: %v", err)
	}
	return runs[0]
}

func TestMirrorFollowsUpstream(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	base := len(m.records())
	if base != 2 {
		t.Fatalf("la importación debía dejar 2 @N, dejó %d", base)
	}
	mir := m.enable(gs.URL+"/demo.git", "")
	if len(m.queued) != 1 || m.queued[0] != mir.ID {
		t.Fatalf("la primera sincronización debía quedar en la cola: %v", m.queued)
	}
	// Primera corrida: nada nuevo, pero queda anotado dónde está jig.
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.LastTx != int64(base) || got.LastHead != m.upstreamHead() || got.LastSyncedAt.Valid == false {
		t.Fatalf("tras la primera corrida: %+v", got)
	}
	if r := m.lastRun(mir.ID); r.Result != onboarding.RunNothing {
		t.Errorf("primera corrida: %s", r.Result)
	}
	// Tres confirmaciones nuevas en el origen entran como tres @N, con su autor y su mensaje.
	m.upstream("a.txt", "a\n", "agrega a")
	m.upstream("b.txt", "b\n", "agrega b")
	m.upstream("c.txt", "c\n", "agrega c")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	recs := m.records()
	if len(recs) != base+3 || recs[0].Motive != "agrega c" || recs[2].Motive != "agrega a" || recs[0].Human != "Ana Pérez" {
		t.Fatalf("historia en jig: %+v", recs)
	}
	got = m.mirror(mir.ID)
	if got.LastCount != 3 || got.LastTx != int64(base+3) || got.LastHead != m.upstreamHead() || got.Error != "" {
		t.Errorf("tras traer tres: %+v", got)
	}
	if r := m.lastRun(mir.ID); r.Result != onboarding.RunOK || r.Commits != 3 {
		t.Errorf("corrida: %+v", r)
	}
	// Idempotencia: repetir con la misma punta no entra nada.
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if n := len(m.records()); n != base+3 {
		t.Errorf("una corrida repetida entró cambios: %d", n)
	}
	if r := m.lastRun(mir.ID); r.Result != onboarding.RunNothing {
		t.Errorf("corrida repetida: %s", r.Result)
	}
	// El token no se guardó (repositorio público) y desactivar borra el espejo y su clon.
	if len(got.TokenSealed) != 0 {
		t.Error("no había token que guardar")
	}
	if _, err := os.Stat(filepath.Join(m.svc.WorkDir, "espejos", mir.ID.String()+".git")); err != nil {
		t.Errorf("el clon persistente debía existir: %v", err)
	}
	if err := m.svc.DisableMirror(m.ctx, m.caller(m.owner), m.project); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := m.svc.MirrorOf(m.ctx, m.project.ID); ok {
		t.Error("el espejo debía desaparecer")
	}
	if _, err := os.Stat(filepath.Join(m.svc.WorkDir, "espejos", mir.ID.String()+".git")); !os.IsNotExist(err) {
		t.Errorf("el clon debía borrarse: %v", err)
	}
}

// Con una fusión en el origen jig aplana la historia y los SHA del espejo de jig dejan de coincidir con los del origen: el espejo sigue por
// el árbol, con una rama sintética.
func TestMirrorAfterFlattenedMerge(t *testing.T) {
	m := newMirrorEnv(t)
	srv := sampleRepo(t, m.root) // trae una fusión con --no-ff
	gs := serveGit(t, srv, "")
	m.importProject(gs.URL + "/demo.git")
	base := len(m.records())
	mir := m.enable(gs.URL+"/demo.git", "")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := m.mirror(mir.ID); got.Status != onboarding.MirrorActive || got.LastTx != int64(base) {
		t.Fatalf("primera corrida: %+v", got)
	}
	m.upstream("nuevo.txt", "n\n", "cambio tras la fusión")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	recs := m.records()
	if len(recs) != base+1 || recs[0].Motive != "cambio tras la fusión" || recs[0].Human != "Ana Pérez" {
		t.Fatalf("historia en jig: %+v", recs)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.LastCount != 1 || got.LastUpstreamSha != m.upstreamHead() {
		t.Errorf("estado: %+v", got)
	}
	// Una segunda ronda sigue funcionando: ahora la cabeza de jig es la sintética.
	m.upstream("otro.txt", "o\n", "otro más")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if n := len(m.records()); n != base+2 {
		t.Errorf("segunda ronda: %d @N", n)
	}
}

// jigLand entra un cambio propio en jig por la CLI (lo que git no conoce): provoca la divergencia.
func jigLand(t *testing.T, m *mirrorEnv, file, content string) {
	t.Helper()
	folder := jigStartDir(t, m.jd, m.project.JigdProject)
	if err := os.WriteFile(filepath.Join(folder, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(jigdtest.CLI(t), "land", "cambio propio de jig")
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "JIG_HOME="+m.jd.home, "JIG_AGENT=prueba")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("jig land: %v\n%s", err, out)
	}
}

func TestMirrorPausesOnLocalDivergence(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	mir := m.enable(gs.URL+"/demo.git", "")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	jigLand(t, m, "solo-en-jig.txt", "propio\n")
	before := len(m.records())
	m.upstream("a.txt", "a\n", "agrega a")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PauseDiverged || got.Error == "" {
		t.Fatalf("debía pausarse por divergencia: %+v", got)
	}
	if n := len(m.records()); n != before {
		t.Errorf("no debía entrar nada: %d -> %d", before, n)
	}
	if r := m.lastRun(mir.ID); r.Result != onboarding.RunPaused {
		t.Errorf("corrida: %+v", r)
	}
	if _, ok := m.svc.PausedMirror(m.ctx, m.project.ID); !ok {
		t.Error("la portada debía poder avisar de la pausa")
	}
	// Pausado no se intenta de nuevo ni «Traer ahora» lo fuerza.
	if err := m.svc.SyncMirrorNow(m.ctx, m.caller(m.owner), m.project); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("traer ahora estando pausado: %v", err)
	}
	if ids, _ := m.svc.DueMirrors(m.ctx); len(ids) != 0 {
		t.Errorf("un espejo pausado no vence: %v", ids)
	}
	// Reanudar busca el punto común otra vez: el estado de jig ya no coincide con el origen y se vuelve a pausar, sin forzar nada.
	if err := m.svc.ResumeMirror(m.ctx, m.caller(m.owner), m.project, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got = m.mirror(mir.ID)
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PauseNoCommonBase {
		t.Fatalf("tras reanudar con cambios propios: %+v", got)
	}
	if n := len(m.records()); n != before {
		t.Errorf("tampoco debía entrar nada: %d -> %d", before, n)
	}
}

func TestMirrorBadToken(t *testing.T) {
	m := newMirrorEnv(t)
	srv := m.linearRepo()
	open := serveGit(t, srv, "")
	m.importProject(open.URL + "/demo.git")
	priv := serveGit(t, srv, "secreto")
	mir := m.enable(priv.URL+"/demo.git", "caducado")
	if len(mir.TokenSealed) == 0 {
		t.Fatal("el token debía quedar guardado, cifrado")
	}
	if strings.Contains(string(mir.TokenSealed), "caducado") {
		t.Error("el token está en claro")
	}
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PauseToken {
		t.Fatalf("debía pausarse por el token: %+v", got)
	}
	if strings.Contains(got.Error, "caducado") {
		t.Errorf("el error muestra el token: %q", got.Error)
	}
	// Un lector no reanuda; el dueño pega un token bueno y sigue.
	if err := m.svc.ResumeMirror(m.ctx, m.caller(m.reader), m.project, "secreto"); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("lector reanudando: %v", err)
	}
	if err := m.svc.ResumeMirror(m.ctx, m.caller(m.owner), m.project, "secreto"); err != nil {
		t.Fatal(err)
	}
	m.upstream("a.txt", "a\n", "agrega a")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if got = m.mirror(mir.ID); got.Status != onboarding.MirrorActive || got.LastCount != 1 {
		t.Fatalf("tras el token nuevo: %+v", got)
	}
}

func TestMirrorTransientFailureRetries(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	target, _ := url.Parse(gs.URL)
	var down atomic.Bool
	proxy := httputil.NewSingleHostReverseProxy(target)
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "caído", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(flaky.Close)
	mir := m.enable(flaky.URL+"/demo.git", "")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	m.upstream("a.txt", "a\n", "agrega a")
	down.Store(true)
	// Un intento que no es el último devuelve el error para que la cola reintente, y el espejo sigue activo y libre.
	if err := m.run(mir.ID, false); err == nil {
		t.Fatal("una caída del origen debía pedir reintento")
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.RunningSince.Valid {
		t.Fatalf("tras la caída: %+v", got)
	}
	// El último intento deja la corrida como fallida, sin pausar, y se vuelve a intentar al llegar el intervalo.
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got = m.mirror(mir.ID)
	if got.Status != onboarding.MirrorActive || got.Error == "" || m.lastRun(mir.ID).Result != onboarding.RunFailed {
		t.Fatalf("tras agotar los intentos: %+v", got)
	}
	// Vuelve el origen: la siguiente corrida trae lo pendiente.
	down.Store(false)
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if got = m.mirror(mir.ID); got.LastCount != 1 || got.Error != "" {
		t.Fatalf("tras recuperarse: %+v", got)
	}
}

func TestMirrorBranchDeletedAndRules(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	m.importProject(gs.URL + "/demo.git")
	c := m.caller(m.owner)
	// Reglas del formulario.
	for name, req := range map[string]onboarding.MirrorRequest{
		"sin rama":         {Project: m.project, URL: gs.URL + "/demo.git"},
		"intervalo corto":  {Project: m.project, URL: gs.URL + "/demo.git", Branch: "main", Interval: time.Minute},
		"ni https ni ssh":  {Project: m.project, URL: "git://github.com/a/b", Branch: "main"},
		"token con salto":  {Project: m.project, URL: gs.URL + "/demo.git", Branch: "main", Token: "a\nb"},
		"rama sospechosa":  {Project: m.project, URL: gs.URL + "/demo.git", Branch: "--upload-pack=x"},
		"intervalo enorme": {Project: m.project, URL: gs.URL + "/demo.git", Branch: "main", Interval: 30 * 24 * time.Hour},
	} {
		if _, err := m.svc.EnableMirror(m.ctx, c, req); accounts.KindOf(err) != accounts.KindInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Un lector no activa el espejo.
	if _, err := m.svc.EnableMirror(m.ctx, m.caller(m.reader), onboarding.MirrorRequest{Project: m.project, URL: gs.URL + "/demo.git", Branch: "main"}); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("lector: %v", err)
	}
	mir := m.enable(gs.URL+"/demo.git", "")
	if _, err := m.svc.EnableMirror(m.ctx, c, onboarding.MirrorRequest{Project: m.project, URL: gs.URL + "/demo.git", Branch: "main"}); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("segundo espejo: %v", err)
	}
	// Una rama que no existe pausa con un motivo claro.
	if _, err := m.svc.Pool.Exec(m.ctx, `UPDATE project_mirrors SET branch = 'no-existe' WHERE id = $1`, mir.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	got := m.mirror(mir.ID)
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PauseBranchGone {
		t.Fatalf("rama borrada: %+v", got)
	}
	// Pausar a mano y la auditoría de todo lo hecho.
	if err := m.svc.ResumeMirror(m.ctx, c, m.project, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.svc.PauseMirror(m.ctx, c, m.project); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := m.svc.Pool.QueryRow(m.ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'project.mirror.%' AND resource_id = $1`, m.project.Slug).Scan(&n); err != nil || n < 4 {
		t.Errorf("auditoría del espejo: %d eventos (%v)", n, err)
	}
}
