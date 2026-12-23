package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Sin opciones lee los topes; con ellas manda solo lo dado, y la negativa a un agente sale como sin permiso.
func TestModerarTopes(t *testing.T) {
	var visto string
	codigo := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		w.WriteHeader(codigo)
		if codigo != http.StatusOK {
			_, _ = io.WriteString(w, `{"error":{"code":"people_only","message":"Es de personas."}}`)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"participation":{"open_caps":{"issues":3,"proposals":0,"discussions":0}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"issues":3,"proposals":2,"discussions":0}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, salida, _ := correr(dir, "moderar", "topes", "o/p")
	if code != salidaBien || visto != "GET /api/v1/projects/o/p/contributing " || !strings.Contains(salida, "Issues: hasta 3 a la vez.") ||
		!strings.Contains(salida, "Propuestas: sin tope de abiertos.") {
		t.Fatalf("leer: %d %q %q", code, visto, salida)
	}
	if code, _, _ := correr(dir, "moderar", "topes", "o/p", "--propuestas", "2"); code != salidaBien ||
		visto != `PATCH /api/v1/projects/o/p/moderation/open-caps {"proposals":2}` {
		t.Fatalf("poner: %d %q", code, visto)
	}
	codigo = http.StatusForbidden
	if code, _, errores := correr(dir, "moderar", "topes", "o/p", "--issues", "0"); code == salidaBien || !strings.Contains(errores, "personas") {
		t.Fatalf("agente: %d %q", code, errores)
	}
}

// El límite temporal: ver, poner con su plazo (obligatorio) y quitar.
func TestModerarLimite(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"participation":{"limits":[]}}`)
		case http.MethodPut:
			_, _ = io.WriteString(w, `{"kind":"miembros","until":"2026-12-23T10:00:00Z","new_days":14}`)
		default:
			_, _ = io.WriteString(w, `{"lifted":true}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, salida, errores := correr(dir, "moderar", "limite", "ver", "o/p")
	if code != salidaBien || !strings.Contains(salida, "No hay límites") {
		t.Fatalf("ver: %d %q %q", code, salida, errores)
	}
	if code, _, _ := correr(dir, "moderar", "limite", "poner", "o/p", "miembros"); code != salidaUso {
		t.Fatalf("sin plazo: %d", code)
	}
	code, salida, errores = correr(dir, "moderar", "limite", "poner", "o/p", "miembros", "--plazo", "24h")
	if code != salidaBien || visto != `PUT /api/v1/projects/o/p/moderation/limit {"duration":"24h","kind":"miembros"}` || !strings.Contains(salida, "2026-12-23 10:00 UTC") {
		t.Fatalf("poner: %d %q %q %q", code, visto, salida, errores)
	}
	if code, salida, _ := correr(dir, "moderar", "limite", "quitar", "o/p"); code != salidaBien || visto != "DELETE /api/v1/projects/o/p/moderation/limit " || !strings.Contains(salida, "Límite quitado") {
		t.Fatalf("quitar: %d %q %q", code, visto, salida)
	}
}
