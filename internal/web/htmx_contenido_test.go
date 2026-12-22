package web_test

import (
	"context"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// sinContenido comprueba que a htmx no le llega el cuerpo de un contenido de usuario y que se le manda a abrirlo.
func sinContenido(t *testing.T, e *env, path string) {
	t.Helper()
	w := abrir(e, path, e.cookie, "HX-Request", "true", "HX-Boosted", "true")
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("HX-Redirect") != path || w.Header().Get("Content-Disposition") != "" {
		t.Errorf("%s con HX-Request: %d, %d bytes, %v", path, w.Code, w.Body.Len(), w.Header())
	}
	// La navegación que sigue lo entrega como siempre.
	if w := abrir(e, path, e.cookie); w.Code != http.StatusOK || w.Body.Len() == 0 || w.Header().Get("HX-Redirect") != "" {
		t.Errorf("%s sin htmx: %d %v", path, w.Code, w.Header())
	}
}

func TestHTMXRequestToRawAndDownloadsHasNoContent(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		for _, path := range []string{
			"/equipo/jig/crudo/a.go", "/equipo/jig/crudo/@3/a.go", "/equipo/jig/crudo/@3/a.go?descargar=1", "/equipo/jig/crudo/README.md",
			"/api/v1/projects/equipo/jig/file?path=a.go&format=raw",
		} {
			if strings.HasPrefix(path, "/api/") && abrir(e, path, e.cookie).Code != http.StatusOK {
				continue // la API puede pedir token: entonces no hay contenido que proteger con la sesión
			}
			sinContenido(t, e, path)
		}
	})
}

func TestHTMXRequestToAttachmentsHasNoContent(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	ataque := []byte(`<div hx-post="/ajustes/tokens" hx-trigger="load">x</div>`)
	if w := e.postFiles(t, "/equipo/jig/versiones/v1/adjuntos", map[string][]byte{"nota.txt": ataque, "dibujo.svg": ataque}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir: %d %s", w.Code, w.Body.String())
	}
	for _, name := range []string{"nota.txt", "nota.txt.sha256", "dibujo.svg"} {
		sinContenido(t, e, "/equipo/jig/versiones/v1/descargar/"+name)
	}
}

// El cuerpo de un README, un comentario o una vista previa no lo procesa htmx: todo contenedor .prosa lleva hx-disable.
func TestUserContentContainersDisableHTMX(t *testing.T) {
	tag := regexp.MustCompile(`<[a-z]+\s[^<>]*class="(?:[^"]*\s)?prosa(?:\s[^"]*)?"[^<>]*>`)
	found := 0
	for _, root := range []string{".", "../../web/src/islands"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".templ") || strings.HasSuffix(path, ".jsx")) {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, line := range strings.Split(string(b), "\n") {
				for _, m := range tag.FindAllString(line, -1) {
					found++
					// En la isla de comentarios lo lleva el contenedor de la misma línea.
					if !strings.Contains(m, "hx-disable") && !strings.Contains(line, `class="com-cuerpo" hx-disable`) {
						t.Errorf("%s: falta hx-disable en %s", path, m)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found < 8 {
		t.Fatalf("solo se encontraron %d contenedores .prosa: la prueba ya no mira lo que debe", found)
	}
}

// El enlace del ataque, dentro de un comentario: queda dentro de un .prosa con hx-disable, así que ni se «boostea».
func TestLinkToRawInACommentIsNotBoosted(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		if w := e.postForm(t, "/equipo/jig/issues", url.Values{"titulo": {"mira"}, "body": {"[registro](/equipo/jig/crudo/@3/a.go)"}}); w.Code != http.StatusSeeOther {
			t.Fatalf("crear el issue: %d %s", w.Code, w.Body.String())
		}
		page := body(e.get(t, "/equipo/jig/issues/1"))
		link := strings.Index(page, `href="/equipo/jig/crudo/@3/a.go"`)
		if link < 0 {
			t.Fatalf("el issue no muestra el enlace:\n%s", page)
		}
		open := strings.LastIndex(page[:link], `<div class="prosa"`)
		if open < 0 || !strings.HasPrefix(page[open:], `<div class="prosa" hx-disable`) {
			t.Error("el enlace no está dentro de un .prosa con hx-disable")
		}
	})
}

func TestHTMXRequestToAppLogoHasNoContent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jhc_logo", Name: "Con logo", Dynamic: true,
		RedirectUris: []string{"http://127.0.0.1/cb"}, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE oauth_apps SET logo = $1, logo_type = 'image/png', logo_clean = true WHERE client_id = 'jhc_logo'`,
		[]byte("\x89PNG\r\n\x1a\n<div hx-get=/x hx-trigger=load>")); err != nil {
		t.Fatal(err)
	}
	sinContenido(t, e, "/oauth/apps/jhc_logo/logo")
}

// Con la copia ya en la caché del navegador el servidor no se entera: Vary: HX-Request impide que la que se guardó al
// abrirla (o al verla dentro de un comentario) se le entregue a htmx, también en las instalaciones sin proxy delante.
func TestCachedRawAndAttachmentsVaryOnHXRequest(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		for _, path := range []string{"/equipo/jig/crudo/@3/a.go", "/equipo/jig/crudo/a.go", "/equipo/jig/crudo/@3/a.go?descargar=1"} {
			w := e.get(t, path)
			if w.Code != http.StatusOK || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "HX-Request") {
				t.Errorf("%s: %d, Vary %q", path, w.Code, w.Header().Values("Vary"))
			}
		}
	})
}
