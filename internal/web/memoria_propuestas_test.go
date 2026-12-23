package web_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// llenarMemoria ocupa la parte de las peticiones de tope.Heavy hasta que acabe la prueba.
func llenarMemoria(t *testing.T) {
	t.Helper()
	for range 3 {
		who := uuid.New()
		ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: who} })
		_, release, err := tope.Heavy.Reserve(ctx, tope.Heavy.Total()/4)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
}

// leido anota si alguien llegó a leer el cuerpo.
type leido struct{ si bool }

func (l *leido) Read([]byte) (int, error) { l.si = true; return 0, io.EOF }

// Ver una propuesta sin memoria contesta 503, y aplicar una sugerencia la pide antes del cerrojo de la conversación: con el cerrojo
// ocupado y sin memoria contesta igual, en vez de quedarse esperando con él.
func TestPropuestaSinMemoria(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"uno\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	comment := uuid.NewString()
	pj, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	unlock := e.srv.Proposals().LockSuggestions(pj.ID, "proposal", "1")
	defer unlock()
	llenarMemoria(t)
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond))
	for _, path := range []string{"/equipo/jig/propuestas/1", "/equipo/jig/propuestas/1/diff.json", "/equipo/jig/propuestas/1/actualizar"} {
		if w = e.get(t, path); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	// El formulario de una propuesta nueva o de una versión, ya recibido, se rechaza sin memoria.
	for _, path := range []string{"/equipo/jig/propuestas", "/equipo/jig/propuestas/1/actualizar"} {
		form := &leido{}
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, form)
		r.ContentLength = 3 << 20
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:8080")
		r.AddCookie(e.cookie)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	done := make(chan int, 1)
	go func() {
		done <- e.postForm(t, "/equipo/jig/propuestas/1/sugerencia/"+comment, url.Values{"bloque": {"0"}}).Code
	}()
	select {
	case code := <-done:
		if code != http.StatusServiceUnavailable {
			t.Errorf("sugerencia sin memoria: %d", code)
		}
	case <-time.After(20 * time.Second):
		t.Error("la sugerencia se quedó en el cerrojo sin haber pedido antes la memoria")
	}
}

// Ataque: elegir con el Content-Type una lectura sin ritmo. Lo que no es exactamente el formulario se rechaza antes de leer.
func TestPropuestaSoloAdmiteElFormulario(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const form = "application/x-www-form-urlencoded"
	for _, path := range []string{"/equipo/jig/propuestas", "/equipo/jig/propuestas/1/actualizar"} {
		for _, types := range [][]string{nil, {form + "X"}, {form, form}, {"multipart/form-data; boundary=a"}, {"text/plain"}} {
			sent := &leido{}
			r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, sent)
			r.ContentLength = 3 << 20
			for _, ct := range types {
				r.Header.Add("Content-Type", ct)
			}
			r.Header.Set("Origin", "http://localhost:8080")
			r.AddCookie(e.cookie)
			rec := httptest.NewRecorder()
			e.h.ServeHTTP(rec, r)
			if rec.Code != http.StatusUnsupportedMediaType || sent.si {
				t.Errorf("%s %q: %d, cuerpo leído %v", path, types, rec.Code, sent.si)
			}
		}
	}
}

// pendiente avisa, una vez, cuando piden más cuerpo después de haber recibido los sent bytes que se mandaron.
type pendiente struct {
	io.ReadCloser
	sent, got int
	waiting   chan struct{}
}

func (p *pendiente) Read(b []byte) (int, error) {
	if p.got >= p.sent && p.waiting != nil {
		close(p.waiting)
		p.waiting = nil
	}
	n, err := p.ReadCloser.Read(b)
	p.got += n
	return n, err
}

// Ataque: anunciar un cuerpo grande y no mandarlo. Mientras se espera no hay memoria apartada, y el plazo corta la espera.
func TestPropuestaQueGoteaNoRetieneMemoria(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const mandado = "titulo=a"
	// El plazo del cuerpo va acortado, y se anota el momento en que jighub pide lo que no se mandó.
	waiting := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = &pendiente{ReadCloser: r.Body, sent: len(mandado), waiting: waiting}
		e.h.ServeHTTP(w, r.WithContext(tope.WithBodyGraceForTest(r.Context(), time.Second)))
	}))
	t.Cleanup(srv.Close)
	before := tope.Heavy.Used()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = io.WriteString(conn, "POST /equipo/jig/propuestas HTTP/1.1\r\nHost: localhost:8080\r\nOrigin: http://localhost:8080\r\n"+
		"Content-Type: application/x-www-form-urlencoded\r\nCookie: "+e.cookie.String()+"\r\nContent-Length: 3000000\r\n\r\n"+mandado)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-waiting:
	case <-time.After(30 * time.Second):
		t.Fatal("jighub no llegó a esperar el cuerpo")
	}
	if now := tope.Heavy.Used(); now != before {
		t.Fatalf("memoria apartada mientras llega el cuerpo: %d (antes %d)", now, before)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Minute))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("la conexión siguió esperando el cuerpo: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusRequestTimeout || tope.Heavy.Used() != before {
		t.Fatalf("código %d, memoria apartada %d (antes %d)", res.StatusCode, tope.Heavy.Used(), before)
	}
}

// Sin memoria para proponer o para mover, la página dice que se espere y vuelve con lo escrito.
func TestEditorSinMemoriaNoPierdeLoEscrito(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n"}) // @3
	h := gesAbrir(t, e, "/equipo/jig/mover/docs")
	org, err := e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	llenarMemoria(t)
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond))
	w := e.postForm(t, "/equipo/jig/mover", gesForm(3, h, "docs", "guias", "mueve las guías"))
	expect(t, w, http.StatusServiceUnavailable, "Espera unos segundos", "mueve las guías", "guias")
	if w.Header().Get("Retry-After") == "" {
		t.Error("mover: falta Retry-After")
	}
	// Quien no puede entrar cambios propone, y proponer aparta memoria.
	fuera := e.addUser(t, "fuera", "", false)
	e.sessionFor(t, fuera.ID)
	w = e.postForm(t, "/equipo/jig/editar", edForm("guardar", 3, edHash(edA2), "a.go", "a.go", "package a // lo escrito\n", "mi motivo"))
	expect(t, w, http.StatusServiceUnavailable, "Espera unos segundos", "lo escrito", "mi motivo")
}
