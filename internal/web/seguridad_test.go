package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/config"
)

func testServer(cfg config.Config) *Server {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://jighub.test"
	}
	return &Server{cfg: cfg, origin: strings.TrimRight(cfg.BaseURL, "/")}
}

func ok200(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }

func req(method, path, remote string, hdr map[string]string) *http.Request {
	r := httptest.NewRequest(method, "https://jighub.test"+path, nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestGuardRateLimit(t *testing.T) {
	s := testServer(config.Config{})
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	lim := newWindowLimiter(3, time.Minute)
	lim.now = func() time.Time { return now }
	h := s.guardWith(http.HandlerFunc(ok200), lim)
	do := func(path, remote string, hdr map[string]string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req("GET", path, remote, hdr))
		return w
	}
	for i := 0; i < 3; i++ {
		if w := do("/proyectos", "203.0.113.9:1", nil); w.Code != 200 {
			t.Fatalf("petición %d: %d", i+1, w.Code)
		}
	}
	w := do("/proyectos", "203.0.113.9:1", nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "61" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("la cuarta debe dar 429 con Retry-After: %d %v", w.Code, w.Header())
	}
	now = now.Add(20 * time.Second)
	if w := do("/proyectos", "203.0.113.9:1", nil); w.Code != 429 || w.Header().Get("Retry-After") != "41" {
		t.Fatalf("a los 20 s sigue limitada, faltan 40 s: %d %q", w.Code, w.Header().Get("Retry-After"))
	}
	// Otra IP no se ve afectada.
	if w := do("/proyectos", "203.0.113.10:1", nil); w.Code != 200 {
		t.Fatalf("otra IP: %d", w.Code)
	}
	// Lo estático y las sondas no cuentan, aunque la IP esté agotada.
	for _, p := range []string{"/static/app.css", "/salud", "/listo", "/metrics"} {
		for i := 0; i < 10; i++ {
			if w := do(p, "203.0.113.9:1", nil); w.Code != 200 {
				t.Fatalf("%s no debe limitarse: %d", p, w.Code)
			}
		}
	}
	// Tras la ventana vuelve a servir.
	now = now.Add(time.Minute)
	if w := do("/proyectos", "203.0.113.9:1", nil); w.Code != 200 {
		t.Fatalf("tras la ventana: %d", w.Code)
	}
}

func TestGuardRateLimitUsesRealIPBehindProxy(t *testing.T) {
	s := testServer(config.Config{TrustedProxies: proxies("172.18.0.2/32")})
	lim := newWindowLimiter(2, time.Minute)
	h := s.clientAddr(s.guardWith(http.HandlerFunc(ok200), lim))
	do := func(remote, xff string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req("GET", "/colecciones", remote, map[string]string{"X-Forwarded-For": xff}))
		return w.Code
	}
	// Dos personas distintas detrás del mismo proxy no se pisan.
	for i := 0; i < 2; i++ {
		if c := do("172.18.0.2:1", "198.51.100.1"); c != 200 {
			t.Fatal(c)
		}
	}
	if c := do("172.18.0.2:1", "198.51.100.1"); c != 429 {
		t.Fatalf("la primera persona debía agotar su cupo: %d", c)
	}
	if c := do("172.18.0.2:1", "198.51.100.2"); c != 200 {
		t.Fatalf("la segunda persona no debe pagar por la primera: %d", c)
	}
	// Quien llega directo e inventa X-Forwarded-For no se libra del límite cambiándolo en cada petición.
	for i := 0; i < 2; i++ {
		_ = do("203.0.113.50:1", "9.9.9."+string(rune('1'+i)))
	}
	if c := do("203.0.113.50:1", "9.9.9.9"); c != 429 {
		t.Fatalf("X-Forwarded-For de un cliente directo no cuenta: %d", c)
	}
	// Tampoco quien llega directo desde la red interna sin ser el proxy declarado.
	for i := 0; i < 2; i++ {
		_ = do("10.0.0.7:1", "9.9.8."+string(rune('1'+i)))
	}
	if c := do("10.0.0.7:1", "9.9.8.9"); c != 429 {
		t.Fatalf("una dirección privada sin declarar no se libra con X-Forwarded-For: %d", c)
	}
	// Ni, detrás del proxy, escribiendo una dirección nueva a la izquierda de la que añade el proxy.
	for i := 0; i < 2; i++ {
		_ = do("172.18.0.2:1", "9.9.7."+string(rune('1'+i))+", 10.2.3.4")
	}
	if c := do("172.18.0.2:1", "9.9.7.9, 10.2.3.4"); c != 429 {
		t.Fatalf("lo que escribe el visitante no le da otro cupo: %d", c)
	}
	if c := do("172.18.0.2:1", "10.2.3.5"); c != 200 {
		t.Fatalf("otra persona de la red interna tiene su propio cupo: %d", c)
	}
}

func TestGuardBodyLimits(t *testing.T) {
	s := testServer(config.Config{})
	var read int64
	h := s.guardWith(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		read = n
		if err != nil {
			http.Error(w, "grande", http.StatusRequestEntityTooLarge)
		}
	}), newWindowLimiter(1000, time.Minute))
	post := func(path string, size int, declare bool) int {
		r := httptest.NewRequest("POST", "https://jighub.test"+path, io.LimitReader(zeros{}, int64(size)))
		if !declare {
			r.ContentLength = -1 // sin Content-Length: se corta al leer
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := post("/avisos/guardar", 100<<10, true); c != 200 {
		t.Fatalf("100 KiB en un formulario: %d", c)
	}
	if c := post("/avisos/guardar", 300<<10, true); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("300 KiB declarados: %d", c)
	}
	if c := post("/avisos/guardar", 300<<10, false); c != http.StatusRequestEntityTooLarge || read > bodyLimitWeb {
		t.Fatalf("300 KiB sin Content-Length: %d leyó %d", c, read)
	}
	if c := post("/equipo/jig/propuestas", 3<<20, true); c != 200 {
		t.Fatalf("propuesta de 3 MiB: %d", c)
	}
	if c := post("/equipo/jig/propuestas", 5<<20, true); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("propuesta de 5 MiB: %d", c)
	}
	if c := post("/api/v1/algo", 10<<20, true); c != 200 {
		t.Fatalf("API de 10 MiB: %d", c)
	}
	if c := post("/api/v1/algo", 20<<20, true); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("API de 20 MiB: %d", c)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { return len(p), nil }

func TestSecurityHeaders(t *testing.T) {
	s := testServer(config.Config{})
	h := s.security(http.HandlerFunc(ok200))
	get := func(path string) http.Header {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req("GET", path, "203.0.113.9:1", nil))
		return w.Header()
	}
	hd := get("/proyectos")
	want := map[string]string{
		"Strict-Transport-Security":    "max-age=31536000; includeSubDomains",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "same-origin",
		"Cache-Control":                "no-store",
	}
	for k, v := range want {
		if hd.Get(k) != v {
			t.Errorf("%s = %q, esperaba %q", k, hd.Get(k), v)
		}
	}
	if csp := hd.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "'nonce-") {
		t.Errorf("CSP: %q", csp)
	}
	if strings.Contains(hd.Get("Strict-Transport-Security"), "preload") {
		t.Error("HSTS sin preload")
	}
	for _, p := range []string{"/.well-known/jwks.json", "/.well-known/security.txt", "/api/v1/yo", "/oauth/token"} {
		if got := get(p).Get("Cross-Origin-Resource-Policy"); got != "cross-origin" {
			t.Errorf("%s debe poder leerse desde otros orígenes: CORP=%q", p, got)
		}
		if got := get(p).Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
			t.Errorf("%s: COOP=%q", p, got)
		}
	}
	// Sin https (desarrollo) no hay HSTS.
	dev := testServer(config.Config{BaseURL: "http://localhost:8080"})
	w := httptest.NewRecorder()
	dev.security(http.HandlerFunc(ok200)).ServeHTTP(w, req("GET", "/", "127.0.0.1:1", nil))
	if w.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS solo con https")
	}
}

func TestCachePolicy(t *testing.T) {
	s := testServer(config.Config{})
	do := func(path string, f func(http.ResponseWriter)) string {
		w := httptest.NewRecorder()
		s.security(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f(w) })).ServeHTTP(w, req("GET", path, "203.0.113.9:1", nil))
		return w.Header().Get("Cache-Control")
	}
	html := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-cache") // lo que pone render
		_, _ = io.WriteString(w, "x")
	}
	if got := do("/proyectos", html); got != "no-store" {
		t.Errorf("HTML de sesión: %q", got)
	}
	if got := do("/api/v1/projects/equipo/jig/trunk", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-cache") // lo que pone la API en una lectura con ETag
		_, _ = io.WriteString(w, "{}")
	}); got != "private, no-cache" {
		t.Errorf("lectura de la API: %q", got)
	}
	if got := do("/entrar", func(w http.ResponseWriter) { w.WriteHeader(303) }); got != "no-store" {
		t.Errorf("redirección sin Cache-Control: %q", got)
	}
	if got := do("/equipo/jig/crudo/a.png", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, no-cache")
		_, _ = io.WriteString(w, "x")
	}); got != "private, no-cache" {
		t.Errorf("un archivo con ETag mantiene su revalidación: %q", got)
	}
	if got := do("/equipo/jig/crudo/a.png", func(w http.ResponseWriter) {
		w.Header().Set("Cache-Control", "private, no-cache")
		w.WriteHeader(http.StatusNotModified)
	}); got != "private, no-cache" {
		t.Errorf("un 304 no cambia la caché de la copia guardada: %q", got)
	}
	if got := do("/equipo/jig/crudo/a.png", func(w http.ResponseWriter) {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		_, _ = io.WriteString(w, "x")
	}); got != "private, max-age=31536000, immutable" {
		t.Errorf("lo inmutable por @N no se toca: %q", got)
	}
	if got := do("/static/app-ABC.js", func(w http.ResponseWriter) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = io.WriteString(w, "x")
	}); got != "public, max-age=31536000, immutable" {
		t.Errorf("/static: %q", got)
	}
	if got := do("/static/LICENSE.txt", func(w http.ResponseWriter) { _, _ = io.WriteString(w, "x") }); got != "" {
		t.Errorf("/static sin caché propia no se toca: %q", got)
	}
}

func TestSecurityTxt(t *testing.T) {
	// Sin contacto no se registra.
	s := testServer(config.Config{})
	g := http.NewServeMux()
	s.registerSeguridad(g)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req("GET", "/.well-known/security.txt", "203.0.113.9:1", nil))
	if w.Code != 404 {
		t.Fatalf("sin JIGHUB_SECURITY_CONTACT debe dar 404: %d", w.Code)
	}
	for contact, want := range map[string]string{"seguridad@jighub.example": "Contact: mailto:seguridad@jighub.example\n", "https://jighub.example/seguridad": "Contact: https://jighub.example/seguridad\n"} {
		s = testServer(config.Config{SecurityContact: contact})
		g = http.NewServeMux()
		s.registerSeguridad(g)
		w = httptest.NewRecorder()
		g.ServeHTTP(w, req("GET", "/.well-known/security.txt", "203.0.113.9:1", nil))
		b := w.Body.String()
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || !strings.HasPrefix(b, want) ||
			!strings.Contains(b, "\nExpires: 20") || !strings.Contains(b, "Canonical: https://jighub.test/.well-known/security.txt\n") {
			t.Fatalf("security.txt de %q: %d %q", contact, w.Code, b)
		}
	}
}

// El plazo de lectura y el de escritura no deben cortar un flujo SSE, y sí una respuesta normal que se atasca.
func TestStreamingSurvivesDeadlines(t *testing.T) {
	old := writeBudget
	writeBudget = 150 * time.Millisecond
	defer func() { writeBudget = old }()

	s := testServer(config.Config{})
	slow := func(ct string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", ct)
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			time.Sleep(500 * time.Millisecond) // más que ReadTimeout y que el plazo de escritura
			_, _ = io.WriteString(w, "fin")
			w.(http.Flusher).Flush()
		})
	}
	mux := http.NewServeMux()
	mux.Handle("/sse", slow("text/event-stream"))
	mux.Handle("/pagina", slow("text/html"))
	ts := httptest.NewUnstartedServer(s.security(mux))
	ts.Config.ReadTimeout = 150 * time.Millisecond
	ts.Start()
	defer ts.Close()

	fetch := func(path string) string {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			return "error: " + err.Error()
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return string(b) + "|corte"
		}
		return string(b)
	}
	if got := fetch("/sse"); got != "fin" {
		t.Errorf("SSE cortado por un plazo: %q", got)
	}
	if got := fetch("/pagina"); got == "fin" {
		t.Errorf("una respuesta normal atascada debería haber vencido el plazo de escritura")
	}
}

func TestElTopeAmplioDelFormularioSAMLSoloCubreSusDosRutas(t *testing.T) {
	const base = "/orgs/equipo/seguridad/sso"
	for path, want := range map[string]int64{
		base + "/saml": maxSAMLForm, base + "/saml/leer": maxSAMLForm,
		base: bodyLimitWeb, base + "/dominios": bodyLimitWeb, base + "/saml/certificado/preparar": bodyLimitWeb,
	} {
		if got := bodyLimit(path); got != want {
			t.Errorf("%s: tope %d, quería %d", path, got, want)
		}
	}
}

// En una instalación de empresa, la API con token llega hasta el cupo de la organización; lo demás sigue como estaba.
func TestGuardRitmoConToken(t *testing.T) {
	s := testServer(config.Config{Mode: config.ModeSingle, OrgAgentsPerMinute: globalRatePerMinute + 2})
	lim := newWindowLimiter(1, time.Minute)
	h := s.guardWith(http.HandlerFunc(ok200), lim)
	token := map[string]string{"Authorization": "Bearer abc"}
	for i, c := range []struct {
		path string
		hdr  map[string]string
		want int
	}{{"/api/v1/user", nil, 200}, {"/api/v1/user", nil, 429}, {"/api/v1/user", token, 200}, {"/mcp", token, 200}, {"/proyectos", token, 429}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req("GET", c.path, "203.0.113.9:1", c.hdr))
		if w.Code != c.want {
			t.Fatalf("petición %d: %d, se esperaba %d", i, w.Code, c.want)
		}
	}
}
