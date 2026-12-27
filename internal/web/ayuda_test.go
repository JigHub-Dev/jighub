package web_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"

	"jighub/internal/web"
)

var reHref = regexp.MustCompile(`href="(/[^"#]*)(#[^"]*)?"`)

// La documentación: índice, páginas, búsqueda, y que todo enlace de una página lleve a una pantalla que existe.
func TestAyuda(t *testing.T) {
	e := newEnv(t)
	h, err := web.LoadHelp()
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Pages) < 15 {
		t.Fatalf("faltan páginas de ayuda: %d", len(h.Pages))
	}
	for _, want := range []string{"empezar", "conectar-jig", "tronco", "enjambre", "avisos", "permisos", "tokens", "agentes", "comunidad", "derivados", "discusiones", "api", "de-github-a-jighub", "wiki", "orquestar-un-enjambre"} {
		if _, ok := h.Page(want); !ok {
			t.Errorf("falta la página de ayuda %q", want)
		}
	}

	// Sin cuenta: el índice trae todos los temas, agrupados.
	b := expect(t, e.get(t, "/ayuda"), 200, "Documentación", "Empezar", "Conceptos de jig en la web", "Cuentas y permisos", "Comunidad", `type="search"`)
	for _, p := range h.Pages {
		if !strings.Contains(b, `href="/ayuda/`+p.Slug+`"`) || !strings.Contains(b, p.Title) {
			t.Errorf("el índice no lista %q", p.Slug)
		}
	}
	if strings.Contains(b, "Primeros pasos de tu cuenta") {
		t.Errorf("sin cuenta no se ofrece Primeros pasos")
	}

	// Cada página se ve sin cuenta, con su título y su navegación.
	links := map[string]bool{}
	for _, p := range h.Pages {
		pb := expect(t, e.get(t, "/ayuda/"+p.Slug), 200, p.Title, "Temas de la documentación")
		if strings.Contains(pb, "—") || strings.Contains(pb, "style=") {
			t.Errorf("%s: sin rayas largas ni estilos en línea", p.Slug)
		}
		for _, m := range reHref.FindAllStringSubmatch(pb, -1) {
			links[m[1]] = true
		}
	}
	// La guía «De GitHub a jighub» sale de docs/ (una sola fuente), con sus secciones, el hueco para el asistente y botón de copiar en los comandos.
	gb := expect(t, e.get(t, "/ayuda/de-github-a-jighub"), 200, "De GitHub a jighub", "El mapa de conceptos", "Qué no existe o es distinto", "Migración asistida",
		"git clone jig::mi-proyecto", "jig land", `data-copiar="export PATH=~/.jig/bin:$PATH`, `data-copiado="Comandos copiados"`)
	// Quien se muda no tiene que adivinar el token, lo que se queda ni qué mirar antes de borrar el repositorio viejo.
	for _, want := range []string{"Qué token crear", "read_api", "Contents", "Qué no se trae", "Pull requests abiertos", "Antes de borrar el repositorio viejo", "Lo que sigue apuntando al origen"} {
		if !strings.Contains(gb, want) {
			t.Errorf("la guía de GitHub no dice %q", want)
		}
	}
	if strings.Contains(gb, "Sin wiki") {
		t.Errorf("la guía niega la wiki, que existe")
	}
	if strings.Contains(gb, "# De GitHub a jighub") {
		t.Errorf("el título markdown se coló al texto")
	}
	if got := strings.Count(gb, `<pre tabindex="0"><code class="language-sh">`); got < 4 || got != strings.Count(gb, `class="bloque-copiable"`) {
		t.Errorf("cada bloque de comandos debe tener su botón de copiar: bloques=%d botones=%d", got, strings.Count(gb, `class="bloque-copiable"`))
	}

	// Todo enlace interno de la ayuda existe (las rutas que piden cuenta responden con una redirección a entrar, no 404).
	paths := make([]string, 0, len(links))
	for l := range links {
		if strings.HasPrefix(l, "/static/") {
			continue
		}
		paths = append(paths, l)
	}
	sort.Strings(paths)
	for _, l := range paths {
		if w := e.get(t, l); w.Code == http.StatusNotFound || w.Code >= 500 {
			t.Errorf("enlace roto en la ayuda: %s da %d", l, w.Code)
		}
	}
	if w := e.get(t, "/ayuda/no-existe"); w.Code != http.StatusNotFound {
		t.Errorf("una página inexistente da 404: %d", w.Code)
	}

	// Búsqueda: por título, por texto, sin tildes ni mayúsculas, y sin resultados.
	expect(t, e.get(t, "/ayuda?q=tronco"), 200, "resultados para «tronco»", "Tronco, @N, verde y reversión", "<mark>")
	expect(t, e.get(t, "/ayuda?q=REVERSION+culpable"), 200, "Tronco, @N, verde y reversión")
	expect(t, e.get(t, "/ayuda?q=passkey"), 200, "Tokens", "<mark>passkey</mark>")
	expect(t, e.get(t, "/ayuda?q=zzzxqj"), 200, "Sin resultados para «zzzxqj»", "Ver el índice")
	if res := h.Search("tokens"); len(res) == 0 || res[0].Page.Slug != "tokens" {
		t.Errorf("el título pesa más que el texto: %+v", res)
	}

	// Con cuenta ofrece Primeros pasos.
	e.login(t)
	expect(t, e.get(t, "/ayuda"), 200, "Primeros pasos de tu cuenta")
}

// Quien lee en inglés recibe la página en inglés; quien lee en español, en español.
func TestAyudaSegunElIdioma(t *testing.T) {
	e := newEnv(t)
	for lang, want := range map[string]string{"en": "Opening an issue", "es": "Abrir un issue"} {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/ayuda/issues", nil)
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		expect(t, w, http.StatusOK, want)
	}
}

// Los archivos de ayuda no llevan rayas largas ni flechas decorativas, y empiezan con una cabecera completa.
func TestAyudaEstiloDeLosArchivos(t *testing.T) {
	h, err := web.LoadHelp()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range h.Pages {
		if strings.ContainsAny(p.HTML, "—→⟶➜") {
			t.Errorf("%s: sin rayas largas ni flechas en los textos", p.Slug)
		}
		if strings.Contains(p.HTML, "<script") {
			t.Errorf("%s: la ayuda no lleva scripts", p.Slug)
		}
		if strings.Contains(p.HTML, `.md"`) || strings.Contains(p.HTML, `.md#`) {
			t.Errorf("%s: entre artículos se enlaza sin «.md», que responde 404", p.Slug)
		}
	}
}
