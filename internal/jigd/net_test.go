package jigd_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/scope"
	"jighub/internal/tokens"
)

type fakeAuth struct {
	mu    sync.Mutex
	calls []jigd.TokenRequest
}

func (a *fakeAuth) Token(_ context.Context, r jigd.TokenRequest) (string, time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, r)
	return fmt.Sprintf("tok-%d|%s|%s|%s", len(a.calls), r.Handle, r.Scope, r.JKT), time.Now().Add(5 * time.Minute), nil
}

// memReplay recuerda en memoria las pruebas DPoP del jigd de juguete.
type memReplay struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (m *memReplay) Use(_ context.Context, key []byte, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen[string(key)] {
		return false, nil
	}
	m.seen[string(key)] = true
	return true, nil
}

// netServer es un jigd de red de juguete: valida token y prueba DPoP como jigd (el verificador de referencia es el de jighub).
type netServer struct {
	t       *testing.T
	v       *tokens.DPoPVerifier
	public  string
	mu      sync.Mutex
	hits    map[string]int
	deny401 int
}

func (s *netServer) check(w http.ResponseWriter, r *http.Request) (tok string, ok bool) {
	if got := r.Header.Get("Accept-Language"); got != "es" { // sin ella jig rechaza en inglés
		s.t.Errorf("%s %s pide el idioma %q", r.Method, r.URL.Path, got)
	}
	h := r.Header.Get("Authorization")
	tok = strings.TrimPrefix(h, "DPoP ")
	if !strings.HasPrefix(h, "DPoP ") {
		http.Error(w, `{"ok":false,"error":{"code":"Unauthenticated","message":"no autenticado"}}`, 401)
		return "", false
	}
	s.mu.Lock()
	if s.deny401 > 0 {
		s.deny401--
		s.mu.Unlock()
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"Unauthenticated","message":"no autenticado"}}`))
		return "", false
	}
	s.mu.Unlock()
	proof := r.Header.Get("DPoP")
	htu := s.public + r.URL.Path
	jkt, err := s.v.Verify(r.Context(), proof, r.Method, htu)
	if err != nil {
		s.t.Errorf("prueba DPoP rechazada: %v", err)
		http.Error(w, `{"ok":false,"error":{"code":"Unauthenticated","message":"no autenticado"}}`, 401)
		return "", false
	}
	if !strings.HasSuffix(tok, "|"+jkt) {
		s.t.Errorf("el token no está ligado a la clave de la prueba (jkt %s): %s", jkt, tok)
	}
	var claims struct{ Ath string }
	parts := strings.Split(proof, ".")
	pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(pb, &claims)
	sum := sha256.Sum256([]byte(tok))
	if claims.Ath != base64.RawURLEncoding.EncodeToString(sum[:]) {
		s.t.Errorf("ath no es el hash del token")
	}
	return tok, true
}

func newNet(t *testing.T, mux func(s *netServer, m *http.ServeMux), timeout ...time.Duration) (*jigd.Client, *fakeAuth, *netServer) {
	t.Helper()
	s := &netServer{t: t, v: tokens.NewDPoPVerifier(&memReplay{seen: map[string]bool{}}), public: "https://jigd.prueba", hits: map[string]int{}}
	m := http.NewServeMux()
	mux(s, m)
	srv := httptest.NewTLSServer(m)
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &fakeAuth{}
	cfg := jigd.NetConfig{URL: srv.URL, PublicURL: s.public, CAFile: ca, Auth: a}
	if len(timeout) > 0 {
		cfg.Timeout = timeout[0]
	}
	c, err := jigd.NewNet(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c, a, s
}

// El plazo común no recorta el de las operaciones largas: un borrado que jig termina no puede darse por fallido.
func TestAttackNetTimeoutDoesNotCutLongOps(t *testing.T) {
	slow := func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		time.Sleep(400 * time.Millisecond)
		_, _ = fmt.Fprintf(w, `{"id":%q,"ok":true,"result":{}}`, req.ID)
	}
	c, _, _ := newNet(t, func(_ *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/project_delete", slow)
		m.HandleFunc("POST /v1/log", slow)
		m.HandleFunc("POST /v1/project_access", slow)
	}, 100*time.Millisecond)
	ctx := context.Background()
	if _, err := c.ProjectDelete(ctx, "jig", "jig", ""); err != nil {
		t.Fatalf("borrar tiene su propio plazo: %v", err)
	}
	if _, err := c.Log(ctx, "jig", 0, 0, 1); err == nil || jigd.MaybeDone(err) {
		t.Fatalf("una lectura sigue con el plazo común y no deja nada en duda: %v", err)
	}
	// Una escritura cortada pudo aplicarse: no se cuenta como fallo seguro.
	err := c.SetProjectPublic(ctx, "jig", false)
	if !jigd.MaybeDone(err) || !errors.Is(err, jigd.ErrUnavailable) || !strings.Contains(jigd.Plain(err), "no sabemos si llegó a hacerse") {
		t.Fatalf("escritura cortada: %v (%s)", err, jigd.Plain(err))
	}
}

func TestNetCallSendsDPoPAndRenewsOn401(t *testing.T) {
	c, auth, srv := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/log", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			var req struct {
				ID, Op string
				Args   map[string]any
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Op != "log" || req.Args["project"] != "jig" {
				t.Errorf("cuerpo inesperado: %+v", req)
			}
			_, _ = fmt.Fprintf(w, `{"id":%q,"ok":true,"result":{"project":"jig","tip":7,"records":[]}}`, req.ID)
		})
	})
	srv.deny401 = 1 // la primera vez dice 401: el cliente emite otro token y reintenta una vez
	res, err := c.Log(context.Background(), "jig", 0, 0, 5)
	if err != nil || res.Tip != 7 {
		t.Fatalf("log: %+v %v", res, err)
	}
	if len(auth.calls) != 2 || auth.calls[0].Scope != "all:read" || auth.calls[0].Handle != "" {
		t.Fatalf("debía emitir dos tokens de servicio de lectura: %+v", auth.calls)
	}
	if _, err := c.Log(context.Background(), "jig", 0, 0, 5); err != nil || len(auth.calls) != 2 {
		t.Fatalf("el token vigente se reutiliza: %v %d", err, len(auth.calls))
	}
}

func TestNetErrorsKeepJigCodeAndStatusFallback(t *testing.T) {
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/show", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"id":"1","ok":false,"error":{"code":"NotFound","message":"no existe"}}`))
		})
		m.HandleFunc("POST /v1/folders", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "bad gateway", 502)
		})
	})
	if _, err := c.Show(context.Background(), "jig", 99); !jigd.IsNotFound(err) {
		t.Fatalf("NotFound de jig: %v", err)
	}
	_, err := c.Folders(context.Background(), "jig")
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != "Unavailable" {
		t.Fatalf("un 502 de un proxy se traduce por el estado: %v", err)
	}
}

func TestNetFixedTxReadsUseETag(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/show", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			mu.Lock()
			seen = append(seen, r.Header.Get("If-None-Match"))
			mu.Unlock()
			if r.Header.Get("If-None-Match") == `"e5"` {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("ETag", `"e5"`)
			w.Header().Set("Cache-Control", "private, immutable")
			_, _ = w.Write([]byte(`{"id":"1","ok":true,"result":{"tx":5,"agent":"ana","kind":{"type":"land"},"links":{"in":[],"out":[]}}}`))
		})
	})
	for i := 0; i < 2; i++ {
		sh, err := c.Show(context.Background(), "jig", 5)
		if err != nil || sh.Tx != 5 || sh.Agent != "ana" {
			t.Fatalf("show %d: %+v %v", i, sh, err)
		}
	}
	if len(seen) != 2 || seen[0] != "" || seen[1] != `"e5"` {
		t.Fatalf("la segunda lectura pregunta con If-None-Match: %q", seen)
	}
}

func TestNetApproveActsAsThePersonWithApproveScope(t *testing.T) {
	c, auth, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/approve", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			_, _ = w.Write([]byte(`{"id":"1","ok":true,"result":{"approved":true}}`))
		})
	})
	ctx := jigd.WithIdentity(context.Background(), jigd.Identity{Handle: "ana"})
	if _, err := c.Approve(ctx, "pagos", "A3", "ana"); err != nil {
		t.Fatal(err)
	}
	if len(auth.calls) != 1 || auth.calls[0].Handle != "ana" || auth.calls[0].Scope != "project:pagos:approve" {
		t.Fatalf("el token de aprobar es de la persona y solo de ese proyecto: %+v", auth.calls)
	}
}

// El flujo de todos los proyectos: reconecta reenviando el `id` tal cual (también el de una trama que solo trae `id`), entrega
// proyecto y tronco, y un `reset` no lo corta.
func TestNetStreamAllResumesWithTheFullCursor(t *testing.T) {
	var mu sync.Mutex
	var cursors []string
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			if r.URL.RawQuery != "all=1" {
				t.Errorf("consulta %q", r.URL.RawQuery)
			}
			mu.Lock()
			cursors = append(cursors, r.Header.Get("Last-Event-ID"))
			n := len(cursors)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			switch n {
			case 1: // cortado antes de ningún evento: ya tiene dónde retomar
				fmt.Fprint(w, "retry: 3000\n\nid: v3.09\n\n")
			case 2:
				fmt.Fprint(w, ": keepalive\n\nid: v3.09\n\nid: v3.0a1\nevent: land_entered\ndata: {\"project\":\"a\",\"seq\":1,\"type\":\"land_entered\"}\n\nid: v3.0b7\nevent: reset\ndata: {\"project\":\"b\"}\n\nid: v3.0c0\nevent: raro\ndata: {\"project\":\"b\",\"trunk\":\"principal\",\"tx\":\"no es un número\"}\n\nid: v3.0c1\nevent: land_entered\ndata: {\"project\":\"b\n\nid: v3.0c2\nevent: land_entered\ndata: {\"project\":7}\n\nid: v3.0c3\n\nevent: reauth\ndata: {}\n\n")
			}
		})
	})
	opened := 0
	open := func() { opened++ }
	var got []string
	keep := func(e jigd.Event) error { got = append(got, e.Project+":"+e.Type); return nil }
	first, err := c.StreamAll(context.Background(), "", open, keep)
	if !errors.Is(err, io.EOF) || first != "v3.09" || opened != 1 || len(got) != 0 {
		t.Fatalf("primer flujo: cursor=%q err=%v abierto=%d eventos=%v", first, err, opened, got)
	}
	last, err := c.StreamAll(context.Background(), first, open, keep)
	if !errors.Is(err, jigd.ErrReauth) || last != "v3.0c3" || opened != 2 || strings.Join(got, ",") != "a:land_entered,b:reset,b:raro,:reset,:reset" {
		t.Fatalf("segundo flujo: cursor=%q err=%v abierto=%d eventos=%v", last, err, opened, got)
	}
	if strings.Join(cursors, "|") != "|v3.09" {
		t.Fatalf("reconecta con el último id: %q", cursors)
	}
}

// De un nombre en duda no sale qué pasó, solo que pasó algo: el cursor sigue avanzando y ese evento no vuelve a llegar.
func TestNetStreamAllLeavesOutHeldNames(t *testing.T) {
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "id: v3.0\nevent: access\ndata: {\"project\":\"dudoso\",\"type\":\"access\"}\n\nid: v3.1\nevent: land_entered\ndata: {\"project\":\"dudoso\",\"type\":\"land_entered\",\"agent\":\"ana\"}\n\nid: v3.2\nevent: land_entered\ndata: {\"project\":\"sano\",\"type\":\"land_entered\"}\n\nid: v3.3\nevent: reset\ndata: {\"type\":\"reset\",\"reason\":\"project_gone\",\"project\":\"dudoso\"}\n\nid: v3.4\nevent: reset\ndata: {\"type\":\"reset\",\"reason\":\"cursor_expired\"}\n\n")
		})
	})
	c.SetHeld([]string{"dudoso"})
	var got []string
	last, err := c.StreamAll(context.Background(), "", nil, func(e jigd.Event) error { got = append(got, e.Project+":"+e.Type+e.Agent); return nil })
	if !errors.Is(err, io.EOF) || last != "v3.4" || strings.Join(got, ",") != "dudoso:reset,sano:land_entered,dudoso:reset,:reset" {
		t.Fatalf("cursor=%q err=%v eventos=%v", last, err, got)
	}
}

// Un jigd anterior a `all=1` se distingue de un cursor que ya no sirve: lo primero es un error con nombre, lo segundo vacía el cursor.
func TestNetStreamAllOldJigdAndUnusableCursor(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		old    bool
		cursor string
	}{
		"jigd viejo":  {400, `{"ok":false,"error":{"code":"InvalidArgument","message":"falta el parámetro project"}}`, true, "v3.5"},
		"cursor malo": {400, `{"ok":false,"error":{"code":"InvalidArgument","message":"el cursor no sirve","details":{"reason":"cursor_unusable"}}}`, false, ""},
		"cabeceras":   {431, ``, false, ""},
		"proxy":       {400, `<html>Bad Request</html>`, false, "v3.5"},
		"caído":       {503, `<html>no</html>`, false, "v3.5"},
	} {
		c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
			m.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
		})
		last, err := c.StreamAll(context.Background(), "v3.5", func() { t.Error(name + ": no llegó a abrir") }, nil)
		if err == nil || errors.Is(err, jigd.ErrNoAllStream) != tc.old || last != tc.cursor {
			t.Errorf("%s: cursor=%q err=%v", name, last, err)
		}
	}
}

func TestSocketClientHasNoStream(t *testing.T) {
	c := jigd.New("/no/existe")
	if c.CanStream() {
		t.Fatal("el socket no tiene SSE")
	}
	if _, err := c.StreamAll(context.Background(), "", nil, nil); !errors.Is(err, jigd.ErrNoStream) {
		t.Fatal(err)
	}
}

func TestNetScopesAreA7Only(t *testing.T) {
	auth := &fakeAuth{}
	c, err := jigd.NewNet(jigd.NetConfig{URL: "http://127.0.0.1:1", Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Projects(context.Background())                                                                       // no hay servidor: solo interesa el alcance pedido
	_, _ = c.Approve(jigd.WithIdentity(context.Background(), jigd.Identity{Handle: "ana"}), "pagos", "A1", "ana") // idem
	if len(auth.calls) != 2 || auth.calls[0].Scope != scope.All(scope.Read) || auth.calls[1].Scope != scope.Project("pagos", scope.Approve) {
		t.Fatalf("alcances pedidos: %+v", auth.calls)
	}
}

func TestNetProjectAccessAsksAdminScope(t *testing.T) {
	auth := &fakeAuth{}
	c, err := jigd.NewNet(jigd.NetConfig{URL: "http://127.0.0.1:1", Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	ctx := jigd.WithIdentity(context.Background(), jigd.Identity{Handle: "ana"})
	_ = c.SetProjectPublic(ctx, "pagos", true)          // a nombre de la persona
	_, _ = c.ProjectPublic(context.Background(), "jig") // identidad de servicio: un proyecto llamado jig no es ambiguo
	if len(auth.calls) != 2 ||
		auth.calls[0].Handle != "ana" || auth.calls[0].Scope != scope.Project("pagos", scope.Admin) ||
		auth.calls[1].Handle != "" || auth.calls[1].Scope != "project:jig:admin" {
		t.Fatalf("alcances pedidos: %+v", auth.calls)
	}
}

func TestNetProjectCreateAndDeleteScopes(t *testing.T) {
	auth := &fakeAuth{}
	c, err := jigd.NewNet(jigd.NetConfig{URL: "http://127.0.0.1:1", Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, _ = c.ProjectCreate(ctx, "pagos", nil, "ana", "")
	_, _ = c.GitMirror(ctx, "pagos", false)
	_, _ = c.ProjectDelete(jigd.WithIdentity(ctx, jigd.Identity{Handle: "ana"}), "pagos", "pagos", "ana")
	if len(auth.calls) != 3 || auth.calls[0].Scope != scope.Project("pagos", scope.Create) || auth.calls[1].Scope != scope.All(scope.Read) ||
		auth.calls[2].Scope != scope.Project("pagos", scope.Admin) || auth.calls[2].Handle != "ana" {
		t.Fatalf("alcances pedidos: %+v", auth.calls)
	}
}

// Lo que contesten jigd o un proxy puede repetir la cabecera con el token: no llega a ningún error.
func TestAttackNetTokenNeverInErrors(t *testing.T) {
	bodies := map[string]func(auth string) string{
		"una página de un proxy": func(a string) string { return "<pre>" + a + "</pre>" },
		"cortado por el recorte": func(a string) string { return strings.Repeat("x", 180) + a },
		"un error de jigd": func(a string) string {
			return fmt.Sprintf(`{"ok":false,"error":{"code":"Forbidden","message":%q,"details":{"sent":%q}}}`, a, a)
		},
	}
	for name, body := range bodies {
		c, _, _ := newNet(t, func(_ *netServer, m *http.ServeMux) {
			m.HandleFunc("POST /v1/project_create", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(body(r.Header.Get("Authorization"))))
			})
		})
		_, err := c.ProjectCreate(context.Background(), "pagos", nil, "ana", "")
		if err == nil {
			t.Fatalf("%s: sin error", name)
		}
		text := err.Error()
		var je *jigd.Error
		if errors.As(err, &je) {
			text += string(je.Details)
		}
		if strings.Contains(text, "tok-") {
			t.Errorf("%s: el token llega al error: %s", name, text)
		}
	}
}

func TestNetPropagatesRequestID(t *testing.T) {
	var mu sync.Mutex
	var got []string
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/log", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			mu.Lock()
			got = append(got, r.Header.Get("X-Request-Id"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"1","ok":true,"result":{"project":"jig","tip":1,"records":[]}}`))
		})
	})
	ctx := obs.WithRequestID(context.Background(), "req-0123456789")
	if _, err := c.Log(ctx, "jig", 0, 0, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Log(context.Background(), "jig", 0, 0, 5); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "req-0123456789" || got[1] != "" {
		t.Fatalf("cabecera X-Request-Id: %q", got)
	}
}

func TestCallMetrics(t *testing.T) {
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/show", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"id":"1","ok":false,"error":{"code":"NotFound","message":"no existe"}}`))
		})
	})
	_, _ = c.Show(context.Background(), "jig", 99)
	var b strings.Builder
	obs.Default.Write(&b, "t", nil)
	out := b.String()
	// Los contadores son del proceso y otras pruebas también llaman a show: se comprueba que existan las series, no su valor.
	for _, want := range []string{`jighub_jigd_call_duration_seconds_count{op="show"} `, `jighub_jigd_errors_total{op="show",type="NotFound"} `} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

// La comprobación de que el motor busca código espera un rechazo: no cuenta como fallo suyo.
func TestServesCodeSearchIsNotAnError(t *testing.T) {
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/code_search", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := s.check(w, r); !ok {
				return
			}
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"id":"1","ok":false,"error":{"code":"NotFound","message":"no existe"}}`))
		})
	})
	// Los contadores son del proceso, y otras pruebas buscan contra un motor de verdad.
	failures := func() (out []string) {
		var b strings.Builder
		obs.Default.Write(&b, "t", nil)
		for line := range strings.Lines(b.String()) {
			if strings.HasPrefix(line, `jighub_jigd_errors_total{op="code_search"`) {
				out = append(out, line)
			}
		}
		return out
	}
	before := failures()
	if serves, err := c.ServesCodeSearch(context.Background()); err != nil || !serves {
		t.Fatalf("serves %v, err %v", serves, err)
	}
	if after := failures(); !slices.Equal(before, after) {
		t.Errorf("la comprobación cuenta como fallo: %q, antes %q", after, before)
	}
}
