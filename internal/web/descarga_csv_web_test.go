package web_test

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// filasCSV exige un CSV de descarga y devuelve sus líneas, con la cabecera primero.
func filasCSV(t *testing.T, w *httptest.ResponseRecorder) [][]string {
	t.Helper()
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("descarga: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestCSVDeIssues(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	e.get(t, "/equipo/jig/tronco")
	for _, title := range []string{"=HYPERLINK(1)", "Se cierra luego"} {
		if w := e.post(t, base, url.Values{"titulo": {title}, "body": {"x"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir %q: %d", title, w.Code)
		}
	}
	e.post(t, base+"/2/estado", url.Values{"motivo": {"no-se-hara"}}, nil)
	expect(t, e.get(t, base), 200, "Descargar CSV", base+"/csv?q=is%3Aopen")

	// Sin filtro, como la lista: solo los abiertos, y el título no se lee como fórmula.
	rows := filasCSV(t, e.get(t, base+"/csv"))
	title := slices.Index(rows[0], "titulo")
	if len(rows) != 2 || rows[1][title] != "'=HYPERLINK(1)" {
		t.Fatalf("abiertos: %q", rows)
	}
	if strings.Contains(strings.Join(rows[0], ","), "correo") {
		t.Fatal("no hay columnas de correo")
	}
	rows = filasCSV(t, e.get(t, base+"/csv?q=is%3Aclosed"))
	if len(rows) != 2 || rows[1][title] != "Se cierra luego" {
		t.Fatalf("cerrados: %q", rows)
	}

	// Pide sesión: sin ella no sale nada.
	cookie := e.cookie
	e.cookie = nil
	if w := e.get(t, base+"/csv"); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "HYPERLINK") {
		t.Fatalf("sin sesión: %d", w.Code)
	}
	e.cookie = cookie

	// Freno de ritmo por persona (ya van dos descargas).
	var last *httptest.ResponseRecorder
	for range 9 {
		last = e.get(t, base+"/csv")
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Fatalf("la undécima: %d", last.Code)
	}
}
