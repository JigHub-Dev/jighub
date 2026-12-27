package onboarding_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): contra un jigd real (con `host_only`) y un destino servido por git http-backend con
// receive-pack. La historia llega por `git_bundle`; con un jigd que no lo tiene, estas pruebas se saltan.

const pushToken = "s3creto"

type pushEnv struct {
	*env
	root      string
	project   store.Project
	bare, url string
	sent      []uuid.UUID
	down      atomic.Bool // el destino contesta 503
}

// historyProject crea un proyecto con dos cambios en su tronco.
func historyProject(e *env) store.Project {
	e.t.Helper()
	p, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "demo", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.jd.srv.Land(p.JigdProject, "", "segundo", map[string]string{"main.go": "contenido 1\n"})
	return p
}

func newPushEnv(t *testing.T) *pushEnv {
	t.Helper()
	e := newEnv(t)
	if ok, err := e.svc.JD.AcceptsGitBundle(e.ctx); err != nil {
		t.Fatal(err)
	} else if !ok {
		t.Skip("este jigd no tiene git_bundle")
	}
	p := &pushEnv{env: e, project: historyProject(e)}
	p.root, _ = os.MkdirTemp("", "jhm")
	t.Cleanup(func() { os.RemoveAll(p.root) })
	served := filepath.Join(p.root, "destino")
	p.bare = filepath.Join(served, "copia.git")
	if err := os.MkdirAll(p.bare, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, p.bare, nil, "init", "-q", "--bare", "-b", "main")
	git(t, p.bare, nil, "config", "http.receivepack", "true")
	srv := serveGit(t, served, pushToken)
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.down.Load() {
			http.Error(w, "fuera de servicio", http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
	})
	p.url = srv.URL + "/copia.git"
	p.svc.PushAllowPrivate = true
	p.svc.EnqueuePushMirror = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
		p.sent = append(p.sent, id)
		return nil
	}
	return p
}

func (p *pushEnv) author(date string) []string {
	return []string{"GIT_AUTHOR_NAME=Ana Pérez", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana Pérez", "GIT_COMMITTER_EMAIL=ana@example.com",
		"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
}

// records son los @N de jig, del más nuevo al más viejo.
func (p *pushEnv) records() []jigd.Record {
	p.t.Helper()
	res, err := p.jd.client.Log(p.ctx, p.project.JigdProject, 0, 0, 200)
	if err != nil {
		p.t.Fatal(err)
	}
	return res.Records
}

func (p *pushEnv) request() onboarding.PushMirrorRequest {
	return onboarding.PushMirrorRequest{Project: p.project, URL: p.url, Branch: "main", Token: pushToken}
}

func (p *pushEnv) enablePush() store.ProjectPushMirror {
	p.t.Helper()
	m, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), p.request())
	if err != nil {
		p.t.Fatal(err)
	}
	return m
}

func (p *pushEnv) push(id uuid.UUID) {
	p.t.Helper()
	if err := p.svc.RunPushMirror(rls.WithOrg(p.ctx, p.org.ID), id, true); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pushEnv) row() store.ProjectPushMirror {
	p.t.Helper()
	m, err := p.q.GetPushMirrorByProject(p.ctx, p.project.ID)
	if err != nil {
		p.t.Fatal(err)
	}
	return m
}

func (p *pushEnv) rows() (n int) {
	p.t.Helper()
	if err := p.db.QueryRow(p.ctx, "SELECT count(*) FROM project_push_mirrors").Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

// foreign confirma en el destino algo que jighub no envió y devuelve su cabeza.
func (p *pushEnv) foreign() string {
	t := p.t
	dir := filepath.Join(p.root, "ajeno")
	git(t, p.root, nil, "clone", "-q", p.bare, dir)
	if err := os.WriteFile(filepath.Join(dir, "suyo.txt"), []byte("de otra persona\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := p.author("2026-03-01T10:00:00Z")
	git(t, dir, env, "checkout", "-q", "-B", "main")
	git(t, dir, env, "add", "-A")
	git(t, dir, env, "commit", "-q", "-m", "confirmado en el destino")
	git(t, dir, nil, "push", "-q", "origin", "main")
	return git(t, p.bare, nil, "rev-parse", "main")
}

func forbiddenKind(err error) bool {
	var ae *accounts.Error
	return errors.As(err, &ae) && ae.Kind == accounts.KindForbidden
}

func TestPushMirrorSendsTheTrunkAndNeverForces(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	if len(p.sent) != 1 || p.sent[0] != m.ID {
		t.Fatalf("el primer envío debía quedar en la cola: %v", p.sent)
	}
	p.push(m.ID)
	got := p.row()
	if got.Status != onboarding.MirrorActive || got.Error != "" || got.LastTx != int64(len(p.records())) || !got.LastSentAt.Valid {
		t.Fatalf("tras el primer envío: %+v", got)
	}
	mirror, err := p.jd.client.GitMirror(p.ctx, p.project.JigdProject, false)
	if err != nil || mirror.HeadCommit == nil {
		t.Fatal(mirror, err)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != *mirror.HeadCommit || head != got.LastHead {
		t.Fatalf("el destino quedó en %s; jig en %s", head, *mirror.HeadCommit)
	}
	theirs := p.foreign()
	if err := p.svc.RetryPushMirror(p.ctx, p.caller(p.owner), p.project, ""); err != nil {
		t.Fatal(err)
	}
	p.push(m.ID)
	got = p.row()
	if got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PushDiverged || !strings.Contains(got.Error, "No se fuerza") {
		t.Fatalf("con historia ajena debía pararse: %+v", got)
	}
	if strings.Contains(got.Error, pushToken) {
		t.Error("el token salió en el error")
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != theirs {
		t.Fatalf("se pisó lo del destino: %s", head)
	}
}

func TestPushMirrorRefusesADestinationThatWasNotEmpty(t *testing.T) {
	p := newPushEnv(t)
	theirs := p.foreign()
	m := p.enablePush()
	p.push(m.ID)
	if got := p.row(); got.PauseReason != onboarding.PushDiverged || got.LastTx != 0 {
		t.Fatalf("un destino con otra historia: %+v", got)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != theirs {
		t.Fatalf("se pisó lo del destino: %s", head)
	}
}

func TestPushMirrorPermissionsAndOrgRule(t *testing.T) {
	p := newPushEnv(t)
	reader := p.caller(p.reader)
	if _, err := p.svc.EnablePushMirror(p.ctx, reader, p.request()); !forbiddenKind(err) {
		t.Fatalf("un lector no configura el envío: %v", err)
	}
	// Quien mantiene ajusta el proyecto, pero no decide adónde sale su código.
	if err := accounts.New(p.svc.Pool, p.svc.Authz).SetProjectUserRole(p.ctx, p.caller(p.owner), p.project, "lector", authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if _, err := p.svc.EnablePushMirror(p.ctx, reader, p.request()); !forbiddenKind(err) {
		t.Fatalf("un mantenedor no configura el envío: %v", err)
	}
	if p.rows() != 0 {
		t.Fatal("quedó un destino guardado")
	}
	m := p.enablePush()
	if err := p.svc.RetryPushMirror(p.ctx, reader, p.project, "otro-token"); !forbiddenKind(err) {
		t.Errorf("un mantenedor no cambia el token: %v", err)
	}
	if err := accounts.New(p.svc.Pool, p.svc.Authz).SetProjectUserRole(p.ctx, p.caller(p.owner), p.project, "lector", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := p.svc.RetryPushMirror(p.ctx, reader, p.project, ""); !forbiddenKind(err) {
		t.Errorf("un lector no reintenta: %v", err)
	}
	if err := p.svc.PushNowMirror(p.ctx, reader, p.project); !forbiddenKind(err) {
		t.Errorf("un lector no pide envíos: %v", err)
	}
	if err := p.svc.DisablePushMirror(p.ctx, reader, p.project); !forbiddenKind(err) {
		t.Errorf("un lector no lo apaga: %v", err)
	}

	acc := accounts.New(p.svc.Pool, p.svc.Authz)
	rules := accounts.OrgRulesInput{MaxVisibility: authz.VisPublic, ForbidPushMirror: true}
	if err := acc.SetOrgRules(p.ctx, p.caller(p.owner), p.org, rules); err != nil {
		t.Fatal(err)
	}
	if got := p.row(); got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PushRule {
		t.Fatalf("la regla debía parar lo que había: %+v", got)
	}
	if err := p.svc.RetryPushMirror(p.ctx, p.caller(p.owner), p.project, ""); !forbiddenKind(err) {
		t.Errorf("con la regla no se reanuda: %v", err)
	}
	p.push(m.ID)
	if out := git(t, p.bare, nil, "for-each-ref"); out != "" {
		t.Errorf("con la regla salió código: %s", out)
	}
	if err := p.svc.DisablePushMirror(p.ctx, p.caller(p.owner), p.project); err != nil {
		t.Fatalf("apagar vale siempre: %v", err)
	}
	if _, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), p.request()); !forbiddenKind(err) {
		t.Errorf("con la regla no se configura: %v", err)
	}
}

func TestPushMirrorCredentialDiesWithDisableTransferAndDelete(t *testing.T) {
	p := newPushEnv(t)
	p.enablePush()
	if got := p.row(); len(got.TokenSealed) == 0 || strings.Contains(string(got.TokenSealed), pushToken) {
		t.Fatal("el token se guarda cifrado")
	}
	if err := p.svc.DisablePushMirror(p.ctx, p.caller(p.owner), p.project); err != nil {
		t.Fatal(err)
	}
	if p.rows() != 0 {
		t.Fatal("apagar debía borrar la credencial")
	}

	p.enablePush()
	var other uuid.UUID
	if err := p.db.QueryRow(p.ctx, "INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra') RETURNING id").Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(p.ctx, "INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner')", other, p.owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(p.ctx, "SELECT jighub_traspasar_proyecto($1, $2, $3, $4)", p.project.ID, p.org.ID, other, p.owner.ID); err != nil {
		t.Fatal(err)
	}
	if p.rows() != 0 {
		t.Fatal("traspasar debía borrar la credencial")
	}

	var err error
	if p.project, err = p.q.GetProjectByID(p.ctx, p.project.ID); err != nil {
		t.Fatal(err)
	}
	p.enablePush()
	if _, err := p.db.Exec(p.ctx, "DELETE FROM projects WHERE id = $1", p.project.ID); err != nil {
		t.Fatal(err)
	}
	if p.rows() != 0 {
		t.Fatal("borrar el proyecto debía borrar la credencial")
	}
}

// noTemporaries: ningún envío deja su repositorio temporal.
func (p *pushEnv) noTemporaries() {
	p.t.Helper()
	left, err := filepath.Glob(filepath.Join(p.svc.WorkDir, "importaciones", "envio-*"))
	if err != nil || len(left) != 0 {
		p.t.Errorf("quedaron temporales: %v %v", left, err)
	}
}

// basesSpy apunta desde qué @N se pidió cada vez la historia.
type basesSpy struct {
	onboarding.Jigd
	bases []uint64
}

func (s *basesSpy) GitBundle(ctx context.Context, project string, base uint64, path string, max int64) (jigd.GitBundle, error) {
	s.bases = append(s.bases, base)
	return s.Jigd.GitBundle(ctx, project, base, path, max)
}

func TestPushMirrorSendsOnlyWhatIsNewAndResendsADeletedBranch(t *testing.T) {
	p := newPushEnv(t)
	spy := &basesSpy{Jigd: p.svc.JD}
	p.svc.JD = spy
	m := p.enablePush()
	p.push(m.ID)
	first := p.row()
	p.jd.srv.Land(p.project.JigdProject, "", "tercero", map[string]string{"c.txt": "tres\n"})
	p.push(m.ID)
	second := p.row()
	if second.LastTx != first.LastTx+1 || second.Error != "" || spy.bases[len(spy.bases)-1] != uint64(first.LastTx) {
		t.Fatalf("tras el segundo: %+v, se pidió desde %v", second, spy.bases)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != second.LastHead || git(t, p.bare, nil, "rev-parse", "main~1") != first.LastHead {
		t.Fatalf("el destino quedó en %s", head)
	}
	git(t, p.bare, nil, "update-ref", "-d", "refs/heads/main")
	p.push(m.ID)
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != second.LastHead || spy.bases[len(spy.bases)-1] != 0 {
		t.Fatalf("la rama borrada vuelve entera: %s, se pidió desde %v", head, spy.bases)
	}
	p.noTemporaries()
}

func TestPushMirrorSendsNothingWithPrivatePaths(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	p.push(m.ID)
	before := git(t, p.bare, nil, "rev-parse", "main")
	p.jd.srv.Land(p.project.JigdProject, "", "privado", map[string]string{"jig.toml": "[export]\nprivate = [\"secreto/**\"]\n", "secreto/x.txt": "x\n"})
	p.push(m.ID)
	if got := p.row(); got.Status != onboarding.MirrorPaused || got.PauseReason != onboarding.PushPrivate {
		t.Fatalf("con rutas privadas debía pararse: %+v", got)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != before {
		t.Fatalf("salió algo: %s", head)
	}
	p.noTemporaries()
}

func TestPushMirrorSendsNothingAgainstTheExportRules(t *testing.T) {
	p := newPushEnv(t)
	rules := filepath.Join(p.jd.srv.Home, "export-scan")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rules, p.project.JigdProject+".txt"), []byte("contenido\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := p.enablePush()
	p.push(m.ID)
	if got := p.row(); got.PauseReason != onboarding.PushContent || got.LastTx != 0 {
		t.Fatalf("contra las reglas debía pararse: %+v", got)
	}
	if out := git(t, p.bare, nil, "for-each-ref"); out != "" {
		t.Fatalf("salió algo: %s", out)
	}
	p.noTemporaries()
}

func TestPushMirrorRespectsTheSizeCap(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	p.svc.MaxRepoBytes = 16
	p.push(m.ID)
	if got := p.row(); got.PauseReason != onboarding.CodeTooBig || got.Status != onboarding.MirrorPaused {
		t.Fatalf("pasado el tope: %+v", got)
	}
	if out := git(t, p.bare, nil, "for-each-ref"); out != "" {
		t.Fatalf("salió algo: %s", out)
	}
	p.noTemporaries()
}

// rewritten es un jigd cuya historia ya no continúa la enviada: la @N de partida es otra confirmación y la entera, otra historia.
type rewritten struct{ onboarding.Jigd }

func (r rewritten) GitBundle(ctx context.Context, _ string, base uint64, path string, max int64) (jigd.GitBundle, error) {
	if base > 0 {
		return jigd.GitBundle{Tip: base, Base: base, BaseCommit: strings.Repeat("0", 40), Head: strings.Repeat("1", 40), Size: 1}, nil
	}
	return r.Jigd.GitBundle(ctx, "otro", 0, path, max)
}

func TestPushMirrorNeverForcesARewrittenHistory(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	p.push(m.ID)
	before := git(t, p.bare, nil, "rev-parse", "main")
	p.jd.srv.Create("otro", map[string]string{"otra.txt": "otra historia\n"})
	p.svc.JD = rewritten{p.svc.JD}
	p.push(m.ID)
	if got := p.row(); got.PauseReason != onboarding.PushDiverged || !strings.Contains(got.Error, "se rehízo") {
		t.Fatalf("con la historia rehecha: %+v", got)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != before {
		t.Fatalf("se pisó el destino: %s", head)
	}
	p.noTemporaries()
}

// noBundle es un jigd anterior a `git_bundle`.
type noBundle struct{ onboarding.Jigd }

func (noBundle) AcceptsGitBundle(context.Context) (bool, error) { return false, nil }

func TestPushMirrorIsNotOfferedWithoutGitBundle(t *testing.T) {
	m := newEnv(t)
	m.svc.JD = noBundle{m.svc.JD}
	if err := m.svc.PushMirrorsHere(m.ctx); !forbiddenKind(err) {
		t.Fatalf("sin git_bundle el envío no está: %v", err)
	}
}

func TestSweepRemovesOnlyTheLeftoversOfAPush(t *testing.T) {
	m := newEnv(t)
	root := filepath.Join(m.svc.WorkDir, "importaciones")
	old, live := filepath.Join(root, "envio-viejo.git"), filepath.Join(root, "envio-vivo.git")
	for _, dir := range []string{old, live} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	m.svc.Sweep(m.ctx)
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Error("lo de un corte debía borrarse")
	}
	if _, err := os.Stat(live); err != nil {
		t.Error("un envío en marcha no se toca")
	}
}

// Encender el envío saca la historia de aquí: con claves en ella para y dice dónde, y se sigue confirmando las rutas.
func TestEnvioPideConfirmarClaves(t *testing.T) {
	p := newPushEnv(t)
	p.svc.Secrets = &claves.Service{Q: p.q, JD: p.jd.client, Key: claves.Key(p.svc.MasterKey)}
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	p.jd.srv.Land(p.project.JigdProject, "", "clave", map[string]string{"conf.go": "package a\n\nconst k = \"" + key + "\"\n"})
	_, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), p.request())
	var stop *claves.Stop
	if !errors.As(err, &stop) || !stop.Confirmable() || p.rows() != 0 {
		t.Fatalf("sin confirmar: %v", err)
	}
	if !strings.Contains(err.Error(), "conf.go, línea 3 (@3)") || strings.Contains(err.Error(), key) {
		t.Errorf("aviso: %v", err)
	}
	req := p.request()
	req.AllowSecrets = stop.Paths()
	if _, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), req); err != nil || p.rows() != 1 {
		t.Fatalf("confirmado: %v", err)
	}
}

// El motivo y la tarea de `jig land` salen con las claves tapadas, y lo ya enviado no se reescribe en las pasadas siguientes,
// tampoco lo que salió antes de que el detector lo conociera.
func TestEnvioTapaLasClavesDeLosMensajes(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	old, key := "AKIA"+"J4HTN8VQ2MZC6RPD", "AKIA"+"Q7RXM2PL9KD4WZTN"
	head := func(rev string) string { return git(t, p.bare, nil, "rev-parse", rev) }
	land := func(motive, file string) store.ProjectPushMirror {
		t.Helper()
		p.jd.srv.Land(p.project.JigdProject, "", motive, map[string]string{file: motive[:1] + "\n"})
		p.push(m.ID)
		got := p.row()
		if got.Status != onboarding.MirrorActive || got.Error != "" || head("main") != got.LastHead {
			t.Fatalf("envío: %+v", got)
		}
		return got
	}

	tapado.Registrar(func(s string) string { return s })
	t.Cleanup(func() { tapado.Registrar(claves.Marcar) })
	before := land("antes "+old, "a.txt")
	tapado.Registrar(claves.Marcar)

	first := land("usa "+key, "b.txt")
	log := git(t, p.bare, nil, "log", "--format=%B", "main")
	if strings.Contains(log, key) || !strings.Contains(log, "[clave tapada: ") || !strings.Contains(log, old) || head("main~1") != before.LastHead {
		t.Fatalf("primer envío tapado: %s", log)
	}
	second := land("otro cambio", "c.txt")
	if head("main~1") != first.LastHead {
		t.Fatalf("se rehízo lo enviado: %s", head("main~1"))
	}
	git(t, p.bare, nil, "update-ref", "-d", "refs/heads/main")
	p.push(m.ID)
	// Sin rama en el destino vuelve entera, y ahora tapa también lo viejo.
	log = git(t, p.bare, nil, "log", "--format=%B", "main")
	if strings.Contains(log, old) || strings.Contains(log, key) || head("main") == second.LastHead {
		t.Fatalf("la rama borrada vuelve tapada: %s", log)
	}
	p.noTemporaries()
}

// Lo nuevo llega como diferencias contra archivos que solo tiene el destino: git se los pide con la credencial del envío, y no hace
// falta ni la historia entera ni una segunda mirada.
func TestPushMirrorFetchesOnlyTheFilesItNeeds(t *testing.T) {
	p := newPushEnv(t)
	git(t, p.bare, nil, "config", "uploadpack.allowFilter", "true")
	spy := &basesSpy{Jigd: p.svc.JD}
	p.svc.JD = spy
	big := strings.Repeat("una línea bastante larga para que git mande solo la diferencia\n", 200)
	p.jd.srv.Land(p.project.JigdProject, "", "grande", map[string]string{"grande.txt": big, "otro.txt": big + "otro\n"})
	m := p.enablePush()
	p.push(m.ID)
	first := p.row()
	p.jd.srv.Land(p.project.JigdProject, "", "cambio", map[string]string{"grande.txt": big + "una más\n", "copia.txt": big + "otro\n"})
	p.push(m.ID)
	second := p.row()
	if second.Error != "" || second.LastTx != first.LastTx+1 || !slices.Equal(spy.bases, []uint64{0, uint64(first.LastTx)}) {
		t.Fatalf("tras el segundo: %+v, se pidió desde %v", second, spy.bases)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != second.LastHead {
		t.Fatalf("el destino quedó en %s", head)
	}
	p.noTemporaries()
}

// due son los envíos que pide el reloj cuando ya les toca.
func (p *pushEnv) due() []uuid.UUID {
	p.t.Helper()
	if _, err := p.db.Exec(p.ctx, "UPDATE project_push_mirrors SET next_run_at = now()"); err != nil {
		p.t.Fatal(err)
	}
	ids, err := p.svc.DuePushMirrors(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	return ids
}

// Un envío que falló sin nada nuevo que mandar (se pidió a mano, con el destino caído) lo vuelve a pedir el reloj.
func TestPushMirrorRetriesAFailureWithNothingNew(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	p.push(m.ID)
	p.down.Store(true)
	p.push(m.ID)
	if got := p.row(); got.Status != onboarding.MirrorActive || got.Error == "" {
		t.Fatalf("con el destino caído: %+v", got)
	}
	p.down.Store(false)
	if ids := p.due(); !slices.Contains(ids, m.ID) {
		t.Fatalf("el reloj no lo vuelve a pedir: %v", ids)
	}
	if err := p.svc.RunPushMirror(rls.WithOrg(p.ctx, p.org.ID), m.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := p.row(); got.Error != "" || got.Failures != 0 {
		t.Fatalf("al volver el destino: %+v", got)
	}
	if ids := p.due(); len(ids) != 0 {
		t.Fatalf("al día no hay nada que pedir: %v", ids)
	}
	p.noTemporaries()
}

// noTip es un jigd que no sabe decir por dónde va el tronco de este proyecto.
type noTip struct{ onboarding.Jigd }

func (noTip) GitMirror(context.Context, string, bool) (jigd.GitMirrorInfo, error) {
	return jigd.GitMirrorInfo{}, &jigd.Error{Op: "git_mirror", Code: "Internal"}
}

func TestPushMirrorSaysWhenItCannotLookAtTheTrunk(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	p.push(m.ID)
	p.svc.JD = noTip{p.svc.JD}
	if ids := p.due(); !slices.Contains(ids, m.ID) {
		t.Fatalf("se quedaba sin pedir: %v", ids)
	}
	if err := p.svc.RunPushMirror(rls.WithOrg(p.ctx, p.org.ID), m.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := p.row(); got.Error != textos.EntregaBEnvioNoResponde.En(idioma.ES) || got.Failures != 1 {
		t.Fatalf("debía anotarlo: %+v", got)
	}
}

// Un destino que rechaza explicando que la rama está protegida no es una credencial mala.
func TestPushMirrorTellsADestinationRuleFromABadCredential(t *testing.T) {
	p := newPushEnv(t)
	hook := "#!/bin/sh\necho 'GitLab: You are not allowed to push code to protected branches on this project.'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(p.bare, "hooks", "pre-receive"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	m := p.enablePush()
	p.push(m.ID)
	if got := p.row(); got.PauseReason != onboarding.PushRefused || got.Error != textos.EntregaBEnvioRechazado.En(idioma.ES) {
		t.Fatalf("rama protegida: %+v", got)
	}
}

// Un destino que no puede guardar lo recibido (aquí, sin permiso en su carpeta; igual con el disco lleno) se reintenta solo.
func TestPushMirrorRetriesADestinationThatCannotStore(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("como administrador los permisos no frenan")
	}
	p := newPushEnv(t)
	objects := filepath.Join(p.bare, "objects")
	if err := os.Chmod(objects, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(objects, 0o755) })
	m := p.enablePush()
	p.push(m.ID)
	if got := p.row(); got.Status != onboarding.MirrorActive || got.Error != textos.EntregaBEnvioDestinoNoGuardo.En(idioma.ES) {
		t.Fatalf("destino sin poder guardar: %+v", got)
	}
	if err := os.Chmod(objects, 0o755); err != nil {
		t.Fatal(err)
	}
	p.push(m.ID)
	if got := p.row(); got.Error != "" || got.LastTx != int64(len(p.records())) {
		t.Fatalf("al arreglarse: %+v", got)
	}
}

// fullDisk es la historia que no cabe en el disco del servidor.
type fullDisk struct{ onboarding.Jigd }

func (fullDisk) GitBundle(_ context.Context, _ string, _ uint64, path string, _ int64) (jigd.GitBundle, error) {
	return jigd.GitBundle{}, &os.PathError{Op: "write", Path: path, Err: syscall.ENOSPC}
}

func TestPushMirrorSaysWhenTheServerHasNoSpace(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	p.svc.JD = fullDisk{p.svc.JD}
	p.push(m.ID)
	if got := p.row(); got.Status != onboarding.MirrorActive || got.Error != textos.EntregaBEnvioDiscoServidor.En(idioma.ES) {
		t.Fatalf("sin sitio en el servidor: %+v", got)
	}
	p.noTemporaries()
}

// Al borrarse la cuenta que lo configuró, la pantalla dice por qué se paró.
func TestPushMirrorSaysWhenItsAccountWasDeleted(t *testing.T) {
	p := newPushEnv(t)
	p.enablePush()
	if err := p.q.BajaAccesos(p.ctx, store.BajaAccesosParams{UserID: p.owner.ID, Ids: []uuid.UUID{p.owner.ID}, Orgs: []uuid.UUID{}, Runners: []uuid.UUID{}}); err != nil {
		t.Fatal(err)
	}
	got := p.row()
	if got.Status != onboarding.MirrorPaused || got.TokenSealed != nil || got.Error != textos.EntregaBEnvioSinCuenta.En(idioma.ES) {
		t.Fatalf("cuenta borrada: %+v", got)
	}
}

// Parado por una regla de la organización, lo sabe quien mantiene el proyecto: una sola vez.
func TestPushMirrorTellsWhenARuleStopsIt(t *testing.T) {
	p := newPushEnv(t)
	m := p.enablePush()
	rules := accounts.OrgRulesInput{MaxVisibility: authz.VisPublic, ForbidPushMirror: true}
	if err := accounts.New(p.svc.Pool, p.svc.Authz).SetOrgRules(p.ctx, p.caller(p.owner), p.org, rules); err != nil {
		t.Fatal(err)
	}
	told := func() (n int) {
		t.Helper()
		if err := p.db.QueryRow(p.ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND subject = $2", p.owner.ID, "envio:"+m.ID.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	p.due()
	if got := p.row(); told() != 1 || got.Failures != 0 {
		t.Fatalf("avisos: %d, %+v", told(), got)
	}
	p.due()
	if told() != 1 {
		t.Fatalf("avisó otra vez: %d", told())
	}
}

// Publicar una versión pone su etiqueta en el destino sin que se mueva el tronco, sin pisar la que ya esté allí y sin sacar
// borradores ni retiradas; lo que no se puede poner queda dicho.
func TestPushMirrorSendsTheTagsOfPublishedReleases(t *testing.T) {
	p := newPushEnv(t)
	git(t, p.bare, nil, "config", "uploadpack.allowFilter", "true")
	// Con una clave en este mensaje, de aquí en adelante el destino tiene otros nombres que jig.
	p.jd.srv.Land(p.project.JigdProject, "", "usa "+"AKIA"+"Q7RXM2PL9KD4WZTN", map[string]string{"b.txt": "b\n"})
	m := p.enablePush()
	p.push(m.ID)
	tip := p.row().LastTx
	if log := git(t, p.bare, nil, "log", "--format=%B", "main"); !strings.Contains(log, "[clave tapada: ") {
		t.Fatalf("la historia debía salir tapada: %s", log)
	}
	ctx := rls.WithOrg(p.ctx, p.org.ID)
	release := func(tag, trunk, state string, tx int64) store.Release {
		t.Helper()
		r, err := p.q.InsertRelease(ctx, store.InsertReleaseParams{ProjectID: p.project.ID, Trunk: trunk, Tag: tag, Tx: tx, Title: tag,
			Summary: []byte("{}"), State: state, CreatedBy: "ana"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	at := func(rev string) string { return git(t, p.bare, nil, "rev-parse", rev) }
	tags := func() []string {
		return strings.Split(git(t, p.bare, nil, "for-each-ref", "--format=%(refname:short) %(objecttype)", "refs/tags"), "\n")
	}
	run := func() {
		t.Helper()
		if ids := p.due(); !slices.Contains(ids, m.ID) {
			t.Fatalf("el reloj no lo pide: %v", ids)
		}
		if err := p.svc.RunPushMirror(ctx, m.ID, false); err != nil {
			t.Fatal(err)
		}
		if got := p.row(); got.Status != onboarding.MirrorActive || got.Error != "" || got.Failures != 0 {
			t.Fatalf("envío: %+v", got)
		}
		if ids := p.due(); len(ids) != 0 {
			t.Fatalf("lo atendido no se vuelve a pedir: %v", ids)
		}
	}

	release("v1", "principal", "published", 1)
	release("v3", "principal", "published", tip)
	// Publicada antes de crear el envío (o, en uno que ya había, antes de que hubiera etiquetas): no sale sola.
	old := release("v0", "principal", "published", 1)
	if _, err := p.db.Exec(p.ctx, "UPDATE releases SET published_at = now() - interval '1 day' WHERE id = $1", old.ID); err != nil {
		t.Fatal(err)
	}
	release("borrador", "principal", "draft", tip)
	gone := release("retirada", "principal", "published", tip)
	if _, err := p.q.WithdrawRelease(ctx, store.WithdrawReleaseParams{ID: gone.ID, Reason: "mala"}); err != nil {
		t.Fatal(err)
	}
	release("otro", "estable", "published", 1)
	run()
	root := git(t, p.bare, nil, "rev-list", "--max-parents=0", "main")
	if got := tags(); !slices.Equal(got, []string{"v1 commit", "v3 commit"}) || at("v1") != root || at("v3") != at("main") {
		t.Fatalf("etiquetas: %v", got)
	}
	if got := onboarding.SkippedTags(p.row()); len(got) != 1 || got[0].Tag != "otro" || got[0].Why != onboarding.TagTrunk {
		t.Fatalf("sin poner: %+v", got)
	}

	// El destino ya tiene v2 en otra confirmación y v4, anotada, en la buena.
	git(t, p.bare, nil, "tag", "v2", "main")
	git(t, p.bare, p.author("2026-03-01T10:00:00Z"), "tag", "-a", "-m", "allí", "v4", "main")
	annotated := at("v4")
	release("v2", "principal", "published", tip-1)
	release("v4", "principal", "published", tip)
	run()
	if at("v2") != at("main") || at("v4") != annotated {
		t.Fatalf("se pisó una etiqueta: v2 %s, v4 %s", at("v2"), at("v4"))
	}
	clash := slices.DeleteFunc(onboarding.SkippedTags(p.row()), func(x onboarding.SkippedTag) bool { return x.Tag == "otro" })
	if len(clash) != 1 || clash[0] != (onboarding.SkippedTag{Tag: "v2", Why: onboarding.TagExists, Here: at("main~1"), There: at("main")}) {
		t.Fatalf("el choque: %+v", clash)
	}

	// Quitada allí, el siguiente envío la pone.
	git(t, p.bare, nil, "tag", "-d", "v2")
	p.push(m.ID)
	if at("v2") != at("main~1") || len(onboarding.SkippedTags(p.row())) != 1 {
		t.Fatalf("v2 en %s, sin poner %+v", at("v2"), onboarding.SkippedTags(p.row()))
	}

	// Las anteriores, solo si las pide quien puede configurar el envío: un mantenedor no.
	row := p.row()
	if n, err := p.svc.EarlierReleases(ctx, p.project.ID, &row); err != nil || n != 1 || slices.Contains(tags(), "v0 commit") {
		t.Fatalf("antes de pedirlas: %d, %v, %v", n, err, tags())
	}
	if err := accounts.New(p.svc.Pool, p.svc.Authz).SetProjectUserRole(p.ctx, p.caller(p.owner), p.project, "lector", authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if err := p.svc.TagEarlierReleases(ctx, p.caller(p.reader), p.project); !forbiddenKind(err) {
		t.Fatalf("un mantenedor no las pide: %v", err)
	}
	if err := p.svc.TagEarlierReleases(ctx, p.caller(p.owner), p.project); err != nil {
		t.Fatal(err)
	}
	run()
	row = p.row()
	if n, err := p.svc.EarlierReleases(ctx, p.project.ID, &row); err != nil || n != 0 || at("v0") != root {
		t.Fatalf("tras pedirlas: %d, %v, %v", n, err, tags())
	}

	// Un envío nuevo etiqueta lo ya publicado solo si al crearlo se pide.
	for _, earlier := range []bool{false, true} {
		if err := p.svc.DisablePushMirror(p.ctx, p.caller(p.owner), p.project); err != nil {
			t.Fatal(err)
		}
		for _, tag := range strings.Fields(git(t, p.bare, nil, "tag", "-l")) {
			git(t, p.bare, nil, "tag", "-d", tag)
		}
		in := p.request()
		in.TagEarlier = earlier
		again, err := p.svc.EnablePushMirror(p.ctx, p.caller(p.owner), in)
		if err != nil {
			t.Fatal(err)
		}
		p.push(again.ID)
		if got := p.row(); got.Error != "" || slices.Contains(tags(), "v1 commit") != earlier {
			t.Fatalf("envío nuevo, anteriores=%v: %+v, %v", earlier, got, tags())
		}
	}
	p.noTemporaries()
}
