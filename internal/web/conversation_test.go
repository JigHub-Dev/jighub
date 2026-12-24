package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

func (e *env) post(t *testing.T, path string, form url.Values, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if j, ok := hdr["json"]; ok {
		r = httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(j))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r.Header.Set("Origin", "http://localhost:8080")
	if o, ok := hdr["origin"]; ok {
		r.Header.Set("Origin", o)
	}
	if hx := hdr["HX-Request"]; hx != "" {
		r.Header.Set("HX-Request", hx)
	}
	if e.cookie != nil && hdr["anon"] == "" {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestConversationOnAChange(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"

	// Comentario con menciones, referencia y un intento de inyección.
	w := e.post(t, base+"/comentarios", url.Values{"body": {"Mira @3 y @ana <script>alert(1)</script>"}}, nil)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/equipo/jig") {
		t.Fatalf("comentar: %d %s", w.Code, w.Header().Get("Location"))
	}
	b := body(e.get(t, base))
	if !strings.Contains(b, `href="/equipo/jig/cambio/3"`) || strings.Contains(b, "<script>alert") || !strings.Contains(b, "Conversación") {
		t.Fatalf("página con el comentario: %s", b[:min(len(b), 300)])
	}
	// el @3 recibe la referencia entrante
	if b3 := body(e.get(t, "/equipo/jig/cambio/3")); !strings.Contains(b3, "menciona este cambio") && !strings.Contains(b3, "mencionó este cambio") {
		t.Error("@3 debe mostrar que @2 lo menciona")
	}

	// Comentario vacío: aviso, no se guarda.
	w = e.post(t, base+"/comentarios", url.Values{"body": {"  "}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("vacío: %d", w.Code)
	}
	if !strings.Contains(body(e.get(t, base)), "Conversación") {
		t.Fatal("la página sigue viva tras el aviso")
	}

	// Comentario por línea (JSON, como la isla): la línea 1 del lado nuevo existe; la 9 no.
	w = e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"¿y si falla?","path":"a.go","side":"new","line":1}`})
	if w.Code != http.StatusCreated {
		t.Fatalf("comentario por línea: %d %s", w.Code, body(w))
	}
	var th struct {
		ID       string `json:"id"`
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Ctx      []struct{ Text string }
		Comments []struct{ HTML string }
	}
	if err := json.Unmarshal([]byte(body(w)), &th); err != nil || th.Path != "a.go" || th.Line != 1 || len(th.Ctx) == 0 || th.Ctx[len(th.Ctx)-1].Text != "y" || len(th.Comments) != 1 {
		t.Fatalf("hilo devuelto: %+v %v", th, err)
	}
	w = e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"x","path":"a.go","side":"new","line":9}`})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("línea inexistente: %d", w.Code)
	}
	// respuesta y resolución por JSON
	w = e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"Sí, lo cubre","thread":"` + th.ID + `"}`})
	if w.Code != http.StatusCreated || !strings.Contains(body(w), "lo cubre") {
		t.Fatalf("responder: %d %s", w.Code, body(w))
	}
	w = e.post(t, "/equipo/jig/comentarios/"+th.ID+"/resolver", nil, map[string]string{"json": `{"resolved":true}`})
	if w.Code != http.StatusOK || !strings.Contains(body(w), `"resolved":true`) {
		t.Fatalf("resolver: %d %s", w.Code, body(w))
	}
	j := body(e.get(t, base+"/comentarios.json"))
	if !strings.Contains(j, `"canComment":true`) || !strings.Contains(j, "a.go") {
		t.Fatalf("comentarios.json: %s", j)
	}

	// Descripción con historial.
	e.post(t, base+"/descripcion", url.Values{"body": {"## Qué\n\nUno"}}, nil)
	e.post(t, base+"/descripcion", url.Values{"body": {"## Qué\n\nDos"}}, nil)
	b = body(e.get(t, base))
	// El contenido de la gente cuelga del h1 de la página: md baja un nivel sus encabezados («##» sale como h3).
	if !strings.Contains(b, "<h3>Qué</h3>") || !strings.Contains(b, "Dos") || !strings.Contains(b, "editada") {
		t.Fatalf("descripción: %s", b[max(0, strings.Index(b, `id="descripcion"`)):][:600])
	}

	// Revisión: un reparo sin texto se rechaza; con texto queda abierto y el cambio sigue igual de entrado.
	w = e.post(t, base+"/revision", url.Values{"estado": {"concern"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	if strings.Contains(body(e.get(t, base+"/revision")), "reparo abierto") {
		t.Fatal("un reparo sin texto no debe guardarse")
	}
	e.post(t, base+"/revision", url.Values{"estado": {"concern"}, "body": {"Falta la prueba"}}, nil)
	b = body(e.get(t, base+"/revision"))
	if !strings.Contains(b, "reparo abierto") || !strings.Contains(b, "Falta la prueba") {
		t.Fatalf("revisión: %s", b[:min(len(b), 200)])
	}
	if !strings.Contains(body(e.get(t, "/equipo/jig/tronco")), "con reparos") {
		t.Error("el tronco debe marcar el cambio con reparos")
	}
}

func TestLabelsAndFilter(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if b := body(e.get(t, "/equipo/jig/etiquetas")); !strings.Contains(b, "buen primer cambio") {
		t.Fatalf("el juego por defecto debe aparecer: %d", len(b))
	}
	labels, _ := e.q.ListOrgLabels(ctx, org.ID)
	var bug string
	for _, l := range labels {
		if l.Name == "bug" {
			bug = l.ID.String()
		}
	}
	if bug == "" {
		t.Fatal("falta la etiqueta bug")
	}
	if w := e.post(t, "/equipo/jig/cambio/2/etiquetas", url.Values{"etiqueta": {bug}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("poner etiqueta: %d", w.Code)
	}
	if w := e.post(t, "/equipo/jig/etiquetas", url.Values{"nombre": {"prioridad alta"}, "color": {"ea580c"}, "descripcion": {"esta semana"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear etiqueta: %d", w.Code)
	}
	if !strings.Contains(body(e.get(t, "/equipo/jig/etiquetas")), "prioridad alta") {
		t.Error("la etiqueta nueva debe listarse")
	}
	b := body(e.get(t, "/equipo/jig/tronco?q=etiqueta%3Abug"))
	if !strings.Contains(b, "rompe una prueba") || strings.Contains(b, ">primero<") {
		t.Fatalf("el filtro debe dejar solo @2: %s", b[:min(len(b), 100)])
	}
	if b := body(e.get(t, "/equipo/jig/tronco?q=etiqueta%3Ainexistente")); !strings.Contains(b, "No existe la etiqueta") {
		t.Error("una etiqueta desconocida se dice")
	}
}

func TestConversationPermissions(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	// Sin sesión, un proyecto privado responde como uno que no existe, y no se guarda nada.
	w := e.post(t, "/equipo/jig/cambio/2/comentarios", url.Values{"body": {"hola"}}, map[string]string{"anon": "1"})
	if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
		t.Fatalf("anónimo: %d %s", w.Code, w.Header().Get("Location"))
	}
	w = e.post(t, "/equipo/jig/cambio/2/comentarios", nil, map[string]string{"anon": "1", "json": `{"body":"hola"}`})
	if w.Code != http.StatusNotFound { // el proyecto es privado: ni siquiera se dice que existe
		t.Fatalf("anónimo por JSON: %d", w.Code)
	}
	// Origen ajeno: la defensa CSRF corta antes.
	w = e.post(t, "/equipo/jig/cambio/2/comentarios", url.Values{"body": {"hola"}}, map[string]string{"origin": "http://evil.example"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("origen ajeno: %d", w.Code)
	}
	// Un cambio que no existe.
	if w := e.post(t, "/equipo/jig/cambio/99/comentarios", url.Values{"body": {"hola"}}, nil); w.Code != http.StatusNotFound {
		t.Fatalf("@99: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/cambio/2")); strings.Contains(b, "hola") {
		t.Fatal("nada de eso debió guardarse")
	}
}

// liveEnv arma un servidor con el Bus conectado y devuelve cómo abrir un flujo SSE y escuchar sus líneas.
type liveEnv struct {
	e   *env
	ts  *httptest.Server
	bus *live.Bus
}

func (l *liveEnv) org(t *testing.T) uuid.UUID {
	t.Helper()
	o, err := l.e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	return o.ID
}

func newLiveEnv(t *testing.T) *liveEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	bus := live.NewBus()
	srv.SetVivo(nil, bus, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &liveEnv{e: e, ts: ts, bus: bus}
}

// stream abre un flujo y devuelve waitFor(texto, plazo): si una línea lo contiene antes del plazo.
func (l *liveEnv) stream(t *testing.T, path string) func(string, time.Duration) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, l.ts.URL+path, nil)
	req.AddCookie(l.e.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("flujo %s: %v %v", path, resp, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	wait := func(want string, d time.Duration) bool {
		tm := time.After(d)
		for {
			select {
			case ln, ok := <-lines:
				if !ok {
					return false
				}
				if strings.Contains(ln, want) {
					return true
				}
			case <-tm:
				return false
			}
		}
	}
	wait("retry:", time.Second)
	return wait
}

func (l *liveEnv) postForm(t *testing.T, path, form string) {
	t.Helper()
	r, _ := http.NewRequest(http.MethodPost, l.ts.URL+path, strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(l.e.cookie)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if w, err := c.Do(r); err != nil || w.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST %s: %v %v", path, w, err)
	}
}

// La página de un cambio recibe una señal cuando alguien comenta ese mismo @N, y solo entonces.
func TestChangeLiveStreamSignalsOnlyItsOwnChange(t *testing.T) {
	l := newLiveEnv(t)
	wait := l.stream(t, "/equipo/jig/cambio/2/vivo")
	l.postForm(t, "/equipo/jig/cambio/3/comentarios", "body=hola") // otro cambio: no debe llegar nada
	if wait("conversacion", 400*time.Millisecond) {
		t.Fatal("un comentario en @3 no debe avisar a la página de @2")
	}
	l.postForm(t, "/equipo/jig/cambio/2/comentarios", "body=hola")
	if !wait("conversacion", 3*time.Second) {
		t.Fatal("un comentario en @2 debe avisar a su página")
	}
}

// Issues y propuestas usan el mismo mecanismo con su propio tipo: un comentario en el issue 1 avisa a su página y a ninguna otra.
func TestIssueLiveStream(t *testing.T) {
	l := newLiveEnv(t)
	for _, t1 := range []string{"Falla", "Otra"} {
		l.postForm(t, "/equipo/jig/issues", "titulo="+t1+"&campo_que-paso=algo&campo_esperaba=otra+cosa&plantilla=fallo")
	}
	wait := l.stream(t, "/equipo/jig/vivo/issue/1")
	l.postForm(t, "/equipo/jig/issues/2/comentarios", "body=ruido")
	l.postForm(t, "/equipo/jig/cambio/1/comentarios", "body=ruido")
	if wait("conversacion", 400*time.Millisecond) {
		t.Fatal("el issue 1 no debe oír lo de otros objetos")
	}
	l.postForm(t, "/equipo/jig/issues/1/comentarios", "body=Lo reproduzco")
	if !wait("conversacion", 3*time.Second) {
		t.Fatal("un comentario en el issue 1 debe avisar a su página")
	}
	// La isla vivo-sse abre un solo flujo, el del primer data-vivo-sse de la página: tiene que ser el del issue.
	b := body(l.e.get(t, "/equipo/jig/issues/1"))
	if first := regexp.MustCompile(`data-vivo-sse="([^"]*)"`).FindStringSubmatch(b); first == nil || first[1] != "/equipo/jig/vivo/issue/1" || !strings.Contains(b, `id="cambio-vivo"`) {
		t.Fatalf("la página del issue debe declarar su región viva: %q", first)
	}
	// Por ese mismo flujo se refresca el panel «Trabajo en curso»: un land tiene que avisarle.
	p, err := l.e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: l.org(t), Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	l.bus.Send(live.Signal{Project: p.ID, Kind: "land", Tx: 9})
	if !wait("land", 3*time.Second) {
		t.Fatal("un land debe avisar a la ficha del issue")
	}
}

// Lo comentado por la API (jh y MCP) también avisa a la página abierta.
func TestChangeLiveStreamSignalsAPIComments(t *testing.T) {
	l := newLiveEnv(t)
	ctx := context.Background()
	ana := mustUser(t, l.e, "ana")
	raw, _, err := tokens.New(l.e.pl, authz.New(l.e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: "vivo", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectComment}})
	if err != nil {
		t.Fatal(err)
	}
	wait := l.stream(t, "/equipo/jig/cambio/2/vivo")
	r, _ := http.NewRequest(http.MethodPost, l.ts.URL+"/api/v1/projects/equipo/jig/changes/2/comments", strings.NewReader(`{"body":"hola"}`))
	r.Header.Set("Authorization", "Bearer "+raw)
	r.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(r)
	if err != nil || res.StatusCode >= 300 {
		t.Fatalf("comentar por la API: %v %v", res, err)
	}
	res.Body.Close()
	if !wait("conversacion", 3*time.Second) {
		t.Fatal("un comentario por la API en @2 debe avisar a su página")
	}
}
