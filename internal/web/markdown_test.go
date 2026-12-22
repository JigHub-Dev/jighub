package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// postFrom envía un formulario como lo haría el navegador desde una página (con Origin y Referer).
func (e *env) postFrom(t *testing.T, path, referer string, form url.Values, anon bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	if referer != "" {
		r.Header.Set("Referer", "http://localhost:8080"+referer)
	}
	if e.cookie != nil && !anon {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

var (
	taskFormRe = regexp.MustCompile(`id="tarea-([0-9a-f-]{36})" method="post" action="([^"]+)"><input type="hidden" name="rev" value="(\d+)"`)
)

func TestMarkdownInConversation(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"

	// Descripción con casillas, una alerta, código resaltado, un desplegable, una nota al pie y un emoji.
	desc := "Plan :tada:\n\n- [x] primero\n- [ ] segundo\n- [ ] tercero\n\n> [!WARNING]\n> Ojo con el orden\n\n```go\nfunc main() {}\n```\n\n:::details Más datos\ndentro\n:::\n\ncon nota[^1]\n\n[^1]: al pie\n"
	if w := e.post(t, base+"/descripcion", url.Values{"body": {desc}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("descripción: %d", w.Code)
	}
	b := body(e.get(t, base))
	for _, want := range []string{
		"1 de 3 tareas", `class="tareas-resumen"`, `class="casilla"`, `aria-checked="true"`, `class="alerta alerta-aviso"`, "Aviso", `<span class="hl-kd">func</span>`,
		`<details class="desplegable"><summary>Más datos</summary>`, `role="doc-endnotes"`, "🎉",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q en la página", want)
		}
	}
	m := taskFormRe.FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("falta el formulario de las casillas")
	}
	id, action, rev := m[1], m[2], m[3]
	if action != "/equipo/jig/comentarios/"+id+"/tarea" {
		t.Fatalf("acción = %s", action)
	}

	// Marcar la segunda casilla vuelve a la misma página, en la descripción, y la cuenta sube.
	w := e.postFrom(t, action, base, url.Values{"n": {"2"}, "rev": {rev}}, false)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != base+"#descripcion" {
		t.Fatalf("marcar: %d %s", w.Code, w.Header().Get("Location"))
	}
	b = body(e.get(t, base))
	if !strings.Contains(b, "2 de 3 tareas") || !strings.Contains(b, "editada") {
		t.Fatalf("tras marcar: %s", b[:min(len(b), 200)])
	}

	// Sin Referer vuelve a la página del objeto; con la revisión vieja no cambia nada y avisa.
	w = e.postFrom(t, action, "", url.Values{"n": {"3"}, "rev": {rev}}, false)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != base+"#descripcion" {
		t.Fatalf("revisión vieja: %d %s", w.Code, w.Header().Get("Location"))
	}
	b = body(e.get(t, base))
	if !strings.Contains(b, "2 de 3 tareas") || !strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), ";"), "jighub_flash=tarea-vieja") {
		t.Fatalf("la revisión vieja no debe marcar: %s", b[:min(len(b), 200)])
	}

	// Un Referer de otro sitio o de otro proyecto no se usa para volver.
	m = taskFormRe.FindStringSubmatch(b)
	w = e.postFrom(t, action, "/otro/proyecto/cambio/1", url.Values{"n": {"3"}, "rev": {m[3]}}, false)
	if loc := w.Header().Get("Location"); loc != base+"#descripcion" {
		t.Fatalf("Referer ajeno: %s", loc)
	}

	// Sin sesión no se puede.
	if w := e.postFrom(t, action, base, url.Values{"n": {"1"}, "rev": {m[3]}}, true); w.Code == http.StatusSeeOther && strings.HasPrefix(w.Header().Get("Location"), base) {
		t.Errorf("anónimo: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Una casilla que no existe no rompe nada.
	if w := e.postFrom(t, action, base, url.Values{"n": {"99"}, "rev": {m[3]}}, false); w.Code != http.StatusSeeOther {
		t.Errorf("casilla inexistente: %d", w.Code)
	}

	// Un comentario con casillas, intentos de inyección y su propio formulario.
	e.post(t, base+"/comentarios", url.Values{"body": {"- [ ] a\n- [ ] b\n\n<script>alert(1)</script> [x](javascript:alert(1)) :+1:\n\n```\"><script>\nx\n```"}}, nil)
	b = body(e.get(t, base))
	if strings.Contains(b, "<script>alert") || strings.Contains(b, `href="javascript`) || strings.Count(b, `class="tareas-form"`) != 2 {
		t.Fatalf("comentario: formularios=%d", strings.Count(b, `class="tareas-form"`))
	}
	if !strings.Contains(b, ">👍</span>") || !strings.Contains(b, `class="casilla"`) {
		t.Fatal("falta el emoji o las casillas del comentario")
	}
	// Vista previa con las mismas reglas.
	w = e.post(t, "/equipo/jig/vista-previa", url.Values{"body": {"> [!TIP]\n> hola\n\n- [ ] x"}}, nil)
	if pv := body(w); !strings.Contains(pv, "alerta-consejo") || strings.Contains(pv, "<form") || !strings.Contains(pv, `type="checkbox"`) {
		t.Fatalf("vista previa: %s", pv)
	}
}
