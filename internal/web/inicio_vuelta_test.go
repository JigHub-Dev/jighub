package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Aprobar desde una fila de Inicio deja en Inicio y lo dice, aunque la página de aprobaciones lo diga en la dirección.
func TestAprobarDesdeInicioLoDiceEnInicio(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	w := e.cpost(t, "/equipo/jig/aprobaciones/A3/aprobar?volver=%2F", url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("aprobar: %d %s", w.Code, w.Header().Get("Location"))
	}
	if got := inicioTras(t, e, w); !strings.Contains(got, textos.RevisionAgentesAprobHechaAprobada.En(idioma.ES)) {
		t.Fatalf("Inicio no dice que se aprobó:\n%s", got)
	}
}

// inicioTras es el Inicio que ve el navegador después de la respuesta w, con sus cookies.
func inicioTras(t *testing.T, e *env, w *httptest.ResponseRecorder) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	r.AddCookie(e.cookie)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	got := httptest.NewRecorder()
	e.h.ServeHTTP(got, r)
	return got.Body.String()
}

// Desde Inicio decide quien puede decidir en la página: lo de su propio agente tampoco se aprueba por aquí, ni lo anónimo.
func TestAprobarDesdeInicioNoCambiaQuienDecide(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('bea', 'Bea', 'agent', $1)`,
		mustUser(t, e, "ana").ID); err != nil {
		t.Fatal(err)
	}
	const aprobar = "/equipo/jig/aprobaciones/A3/aprobar?volver=%2F"
	// Lo de su agente no se decide: vuelve a Inicio con el motivo, sin página de error y sin mandar nada a jigd.
	vivoCalls.mu.Lock()
	before := len(vivoCalls.list)
	vivoCalls.mu.Unlock()
	w := e.cpost(t, aprobar, url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("aprobar lo de su agente desde Inicio: %d %q", w.Code, w.Header().Get("Location"))
	}
	if got := inicioTras(t, e, w); !strings.Contains(got, textos.RevisionAgentesAprobNoPropio.En(idioma.ES)) {
		t.Errorf("Inicio no dice por qué no se aprobó:\n%s", got)
	}
	vivoCalls.mu.Lock()
	sent := len(vivoCalls.list) - before
	vivoCalls.mu.Unlock()
	if sent != 0 {
		t.Errorf("se mandaron %d decisiones a jigd", sent)
	}
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+aprobar, nil)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	got := httptest.NewRecorder()
	e.h.ServeHTTP(got, r)
	if got.Code == http.StatusOK || got.Header().Get("Location") == "/" {
		t.Errorf("sin sesión: %d %q", got.Code, got.Header().Get("Location"))
	}
}
