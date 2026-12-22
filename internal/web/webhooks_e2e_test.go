package web_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web"
	"jighub/internal/webhooks"
)

var e2eSecretRe = regexp.MustCompile(`whsec_[0-9A-Za-z]{32}`)

// e2eRecv es un receptor local de webhooks: comprueba la firma de cada entrega con webhooks.Verify y guarda el evento.
type e2eRecv struct {
	srv    *httptest.Server
	mu     sync.Mutex
	secret string
	got    []webhooks.Envelope
	used   []bool
	bad    []string
}

func newE2ERecv(t *testing.T) *e2eRecv {
	t.Helper()
	r := &e2eRecv{}
	r.srv = httptest.NewServer(http.HandlerFunc(r.handle))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *e2eRecv) handle(w http.ResponseWriter, req *http.Request) {
	b, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := webhooks.Verify(r.secret, req.Header.Get(webhooks.HeaderSignature), b, time.Now(), 5*time.Minute); err != nil {
		r.bad = append(r.bad, "firma: "+err.Error())
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var env webhooks.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		r.bad = append(r.bad, "cuerpo: "+err.Error())
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if h := req.Header.Get(webhooks.HeaderEvent); h != env.Type {
		r.bad = append(r.bad, "la cabecera "+h+" no coincide con el tipo "+env.Type)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if req.Header.Get(webhooks.HeaderEventID) != env.ID {
		r.bad = append(r.bad, "Jighub-Event-Id no coincide con el id del evento "+env.Type)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	r.got = append(r.got, env)
	r.used = append(r.used, false)
	w.WriteHeader(http.StatusNoContent)
}

func (r *e2eRecv) setSecret(s string) {
	r.mu.Lock()
	r.secret = s
	r.mu.Unlock()
}

// take devuelve la primera entrega aún no consumida de ese tipo y la marca como consumida.
func (r *e2eRecv) take(t *testing.T, typ string) webhooks.Envelope {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, e := range r.got {
		if e.Type == typ && !r.used[i] {
			r.used[i] = true
			return e
		}
	}
	types := []string{}
	for _, e := range r.got {
		types = append(types, e.Type)
	}
	t.Fatalf("no llegó ningún %s al receptor (llegaron: %v; fallos: %v)", typ, types, r.bad)
	return webhooks.Envelope{}
}

func (r *e2eRecv) count(typ string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.got {
		if e.Type == typ {
			n++
		}
	}
	return n
}

// newHookEnv es newEnv con los webhooks abiertos a destinos locales (el receptor es http://127.0.0.1).
func newHookEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(), WebhooksAllowPrivate: true}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	return &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
}

func dataStr(t *testing.T, e webhooks.Envelope, key string) string {
	t.Helper()
	s, _ := e.Data[key].(string)
	return s
}

// dataNum lee un número del `data` (JSON los decodifica como float64).
func dataNum(t *testing.T, e webhooks.Envelope, key string) float64 {
	t.Helper()
	f, ok := e.Data[key].(float64)
	if !ok {
		t.Fatalf("%s: falta el número %q en data: %v", e.Type, key, e.Data)
	}
	return f
}

func subjectOf(t *testing.T, e webhooks.Envelope) (kind, key string) {
	t.Helper()
	m, ok := e.Data["subject"].(map[string]any)
	if !ok {
		t.Fatalf("%s: falta data.subject: %v", e.Type, e.Data)
	}
	kind, _ = m["kind"].(string)
	key, _ = m["key"].(string)
	return kind, key
}

// Los eventos de issue, comentario, propuesta y versión llegan firmados a un receptor local por las rutas reales de la web
// (formularios), sin llamar a Emit a mano. Entrega en línea (sin cola de River) para que cada petición deje ya su entrega hecha.
func TestWebhooksDeIssuesComentariosPropuestasYVersionesDePuntaAPunta(t *testing.T) {
	e := newHookEnv(t)
	e.login(t)
	e.srv.Webhooks().Inline = true
	r := newE2ERecv(t)

	// Un webhook de proyecto con todos los eventos, creado desde Ajustes → Webhooks; el secreto sale una sola vez en esa página.
	page := expect(t, e.cpost(t, "/equipo/jig/ajustes/webhooks", url.Values{"nombre": {"e2e"}, "url": {r.srv.URL + "/hook"}, "formato": {"json"}, "alcance": {"todos"}}), 200, "whsec_")
	sec := e2eSecretRe.FindString(page)
	if sec == "" {
		t.Fatalf("la página de creación no trae el secreto: %.300s", page)
	}
	r.setSecret(sec)

	ok := func(w *httptest.ResponseRecorder, what string) {
		t.Helper()
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d %.300s", what, w.Code, body(w))
		}
	}
	checkCommon := func(env webhooks.Envelope) {
		t.Helper()
		if env.Org != "equipo" || env.Project == nil || env.Project.Slug != "jig" || env.ID == "" {
			t.Errorf("%s: sobre incompleto: org=%q proyecto=%+v id=%q", env.Type, env.Org, env.Project, env.ID)
		}
	}

	e.get(t, "/equipo/jig/tronco") // trae el índice del tronco: los @N solo reciben comentarios si existen

	// ---- issue abierto ----
	w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Falla el arranque"}, "body": {"Pasa siempre."}, "plantilla": {"-"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/issues/1" {
		t.Fatalf("abrir issue: %d %q %.300s", w.Code, w.Header().Get("Location"), body(w))
	}
	ev := r.take(t, webhooks.IssueOpened)
	checkCommon(ev)
	if dataNum(t, ev, "number") != 1 || dataStr(t, ev, "title") != "Falla el arranque" || ev.Actor != "ana" || !strings.HasSuffix(dataStr(t, ev, "url"), "/equipo/jig/issues/1") {
		t.Errorf("issue.opened: %v (actor %q)", ev.Data, ev.Actor)
	}

	// ---- comentario en un land (@2) ----
	ok(e.post(t, "/equipo/jig/cambio/2/comentarios", url.Values{"body": {"Esto rompe la prueba del @2"}}, nil), "comentar el land")
	ev = r.take(t, webhooks.CommentCreated)
	checkCommon(ev)
	if k, key := subjectOf(t, ev); k != "land" || key != "2" || !strings.Contains(dataStr(t, ev, "body"), "rompe la prueba") || !strings.HasSuffix(dataStr(t, ev, "url"), "/equipo/jig/cambio/2") || dataStr(t, ev, "comment_id") == "" {
		t.Errorf("comment.created (land): %v", ev.Data)
	}

	// ---- comentario en el issue ----
	ok(e.post(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Lo reproduzco en mi máquina"}}, nil), "comentar el issue")
	ev = r.take(t, webhooks.CommentCreated)
	if k, key := subjectOf(t, ev); k != "issue" || key != "1" || !strings.Contains(dataStr(t, ev, "body"), "Lo reproduzco") || !strings.HasSuffix(dataStr(t, ev, "url"), "/equipo/jig/issues/1") {
		t.Errorf("comment.created (issue): %v", ev.Data)
	}

	// ---- issue cerrado y reabierto ----
	ok(e.post(t, "/equipo/jig/issues/1/estado", url.Values{"motivo": {"no-se-hara"}}, nil), "cerrar el issue")
	ev = r.take(t, webhooks.IssueClosed)
	checkCommon(ev)
	if dataNum(t, ev, "number") != 1 || dataStr(t, ev, "reason") != issues.NotPlanned || dataStr(t, ev, "title") != "Falla el arranque" {
		t.Errorf("issue.closed: %v", ev.Data)
	}
	ok(e.post(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"reabrir"}}, nil), "reabrir el issue")
	ev = r.take(t, webhooks.IssueReopened)
	if dataNum(t, ev, "number") != 1 || dataStr(t, ev, "title") != "Falla el arranque" {
		t.Errorf("issue.reopened: %v", ev.Data)
	}

	// ---- propuestas: dos abiertas, una unida y otra cerrada ----
	// Issues y propuestas comparten la numeración del proyecto (issues.NextNumber): el issue es #1, las propuestas #2 y #3.
	w = e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "descripcion": {"Cuenta cómo."}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/propuestas/2" {
		t.Fatalf("abrir la primera: %d %q %.300s", w.Code, w.Header().Get("Location"), body(w))
	}
	w = e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Otra nota"}, "modo": {"archivo"}, "ruta": {"docs/nota.md", "", ""}, "contenido": {"nota\n", "", ""}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/propuestas/3" {
		t.Fatalf("abrir la segunda: %d %q %.300s", w.Code, w.Header().Get("Location"), body(w))
	}
	ev = r.take(t, webhooks.ProposalOpened)
	checkCommon(ev)
	if dataNum(t, ev, "number") != 2 || dataStr(t, ev, "title") != "Una guía" || !strings.HasSuffix(dataStr(t, ev, "url"), "/equipo/jig/propuestas/2") {
		t.Errorf("proposal.opened (#2): %v", ev.Data)
	}
	ev = r.take(t, webhooks.ProposalOpened)
	if dataNum(t, ev, "number") != 3 || dataStr(t, ev, "title") != "Otra nota" {
		t.Errorf("proposal.opened (#3): %v", ev.Data)
	}

	ok(e.postSeen(t, "/equipo/jig/propuestas/2/unir", url.Values{"version": {"1"}}), "unir la propuesta #2")
	ev = r.take(t, webhooks.ProposalMerged)
	checkCommon(ev)
	if dataNum(t, ev, "number") != 2 || dataNum(t, ev, "tx") != 4 || dataStr(t, ev, "title") != "Una guía" || !strings.HasSuffix(dataStr(t, ev, "url"), "/equipo/jig/propuestas/2") {
		t.Errorf("proposal.merged: %v", ev.Data)
	}

	ok(e.postForm(t, "/equipo/jig/propuestas/3/cerrar", url.Values{"nota": {"ya no hace falta"}}), "cerrar la propuesta #3")
	ev = r.take(t, webhooks.ProposalClosed)
	checkCommon(ev)
	if dataNum(t, ev, "number") != 3 || dataStr(t, ev, "reason") != "author" || dataStr(t, ev, "title") != "Otra nota" {
		t.Errorf("proposal.closed: %v", ev.Data)
	}

	// ---- versiones: una publicada de golpe y un borrador que se publica después ----
	ok(e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "cambio": {"1"}, "accion": {"publicar"}}), "publicar v0.1")
	ev = r.take(t, webhooks.ReleasePublished)
	checkCommon(ev)
	if dataStr(t, ev, "name") != "v0.1" || dataNum(t, ev, "tx") != 1 || !strings.HasSuffix(dataStr(t, ev, "url"), "/equipo/jig/versiones/v0.1") {
		t.Errorf("release.published (publicada al crear): %v", ev.Data)
	}
	ok(e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.2"}, "cambio": {"3"}, "accion": {"borrador"}}), "crear el borrador v0.2")
	if n := r.count(webhooks.ReleasePublished); n != 1 {
		t.Fatalf("un borrador no es una versión publicada: release.published lleva %d", n)
	}
	ok(e.postForm(t, "/equipo/jig/versiones/v0.2/publicar", url.Values{}), "publicar el borrador v0.2")
	ev = r.take(t, webhooks.ReleasePublished)
	if dataStr(t, ev, "name") != "v0.2" || dataNum(t, ev, "tx") != 3 {
		t.Errorf("release.published (borrador publicado): %v", ev.Data)
	}

	// Ninguna entrega falló la firma, el cuerpo ni las cabeceras; y todas quedaron como entregadas en el historial.
	r.mu.Lock()
	bad := append([]string(nil), r.bad...)
	r.mu.Unlock()
	if len(bad) > 0 {
		t.Fatalf("el receptor rechazó entregas: %v", bad)
	}
	var failed int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM webhook_deliveries WHERE state <> 'delivered'`).Scan(&failed); err != nil {
		t.Fatal(err)
	} else if failed != 0 {
		t.Errorf("%d entregas no quedaron como entregadas", failed)
	}
}
