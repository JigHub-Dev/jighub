package web_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/config"
)

// Ningún artículo de la ayuda nombra una ruta de la API o una pantalla que no exista. Se mira lo que va entre comillas de
// código en el texto: «MÉTODO ruta» (sin /api/v1 delante, o con «…», basta con que coincida el final), las rutas que empiezan
// por /api/v1 y las pantallas de un proyecto, una organización o una cuenta.
func TestLaAyudaSoloNombraRutasQueExisten(t *testing.T) {
	// Con sitios e imágenes en los issues: sus rutas solo se montan si están encendidos, y la ayuda las nombra.
	e := newEnv(t, withSitesDomain, func(c *config.Config) { c.IssueImages = true })
	param := regexp.MustCompile(`\{[^}]*\}|<[^>]*>`)
	segments := func(path string) []string {
		return strings.Split(strings.Trim(param.ReplaceAllString(path, "{}"), "/"), "/")
	}
	type route struct {
		method string
		parts  []string
	}
	var routes []route
	for _, pattern := range e.srv.APIRoutesForTest() {
		method, path, _ := strings.Cut(pattern, " ")
		routes = append(routes, route{method, segments(strings.TrimPrefix(path, "/api/v1"))})
	}
	same := func(a, b []string) bool {
		return slices.EqualFunc(a, b, func(x, y string) bool { return x == y || x == "{}" || y == "{}" })
	}
	// atEnd: la ruta escrita es el final de la de verdad. atStart: es su principio (una familia de rutas).
	exists := func(method, path string, atEnd, atStart bool) bool {
		want := segments(path)
		return slices.ContainsFunc(routes, func(r route) bool {
			if method != "" && r.method != method || len(r.parts) < len(want) {
				return false
			}
			switch {
			case atEnd:
				return same(r.parts[len(r.parts)-len(want):], want)
			case atStart:
				return same(r.parts[:len(want)], want)
			}
			return same(r.parts, want)
		})
	}

	files, err := filepath.Glob("ayuda/*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../../docs/GUIA-DE-GITHUB-A-JIGHUB.md", "../../docs/GUIA-AGENTE-JH.md")
	code := regexp.MustCompile("`([^`]+)`")
	call := regexp.MustCompile(`^((?:GET|POST|PUT|PATCH|DELETE)(?:(?: y |/|, )(?:GET|POST|PUT|PATCH|DELETE))*)\s+((?:/|…|\.\.\.)\S*)`)
	verb := regexp.MustCompile(`GET|POST|PUT|PATCH|DELETE`)
	screen := regexp.MustCompile(`^/(\{org|\{organizaci|organizaci[oó]n/proyecto|equipo/proyecto|orgs/|u/\{)`)
	sample := strings.NewReplacer("organización/proyecto", "equipo/web", "{org}", "equipo", "{organización}", "equipo", "{organizacion}", "equipo",
		"ORG", "equipo", "{proyecto}", "web", "{project}", "web", "{N}", "1", "{n}", "1")
	fenceLine := regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	apiSeen, screenSeen := 0, 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		fence := ""
		for i, line := range strings.Split(string(raw), "\n") {
			if m := fenceLine.FindStringSubmatch(line); m != nil {
				switch {
				case fence == "":
					fence = m[1]
				case strings.HasPrefix(m[1], fence):
					fence = ""
				}
				continue
			}
			if fence != "" {
				continue
			}
			for _, m := range code.FindAllStringSubmatch(line, -1) {
				text := m[1]
				where := filepath.Base(file)
				if c := call.FindStringSubmatch(text); c != nil {
					path, _, _ := strings.Cut(c[2], "?")
					path = strings.TrimRight(path, ".,")
					atEnd := !strings.HasPrefix(path, "/api/v1")
					path = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(path, "..."), "…"), "/api/v1")
					for _, method := range verb.FindAllString(c[1], -1) {
						apiSeen++
						if !exists(method, path, atEnd, false) {
							t.Errorf("%s:%d: la API no tiene %s %s", where, i+1, method, c[2])
						}
					}
					continue
				}
				if rest, ok := strings.CutPrefix(text, "/api/v1"); ok {
					path, _, _ := strings.Cut(rest, "?")
					apiSeen++
					if path != "" && !exists("", path, false, true) {
						t.Errorf("%s:%d: la API no tiene %s", where, i+1, text)
					}
					continue
				}
				// api.md escribe sus rutas sin el /api/v1: no son pantallas.
				if where == "api.md" || !screen.MatchString(text) || strings.ContainsAny(text, "…*") {
					continue
				}
				path, _, _ := strings.Cut(sample.Replace(text), "?")
				path = param.ReplaceAllString(path, "x")
				screenSeen++
				if !e.srv.HasPageForTest(strings.ReplaceAll(path, " ", "")) {
					t.Errorf("%s:%d: ninguna pantalla atiende %s", where, i+1, text)
				}
			}
		}
	}
	if apiSeen < 100 || screenSeen < 50 {
		t.Errorf("se leyeron muy pocas rutas (%d de API, %d pantallas): revisa las expresiones", apiSeen, screenSeen)
	}
}
