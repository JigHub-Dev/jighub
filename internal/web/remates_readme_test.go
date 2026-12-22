package web_test

import (
	"context"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El README se alinea con «Acerca de» sin tocar el relleno de tarjetas ni de código: las reglas de primer hijo de Inicio
// son solo de hijos directos, y el único relleno que se quita es el de una portada `jh-hero` que vaya primero.
func TestAlineacionDeInicioNoTocaTarjetasNiCodigo(t *testing.T) {
	css, err := os.ReadFile("../../web/src/css/codigo.css")
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`(?m)^(\.inicio-readme[^{]*)\{([^}]*)\}`)
	for _, m := range rule.FindAllStringSubmatch(string(css), -1) {
		for _, sel := range strings.Split(m[1], ",") {
			sel = strings.TrimSpace(sel)
			if strings.Contains(sel, ":first-child") && regexp.MustCompile(`\.prosa\s+[^>\s]`).MatchString(sel) {
				t.Errorf("selector descendiente, alcanzaría a lo anidado: %s", sel)
			}
			if strings.Contains(m[2], "padding-top: 0") && !strings.HasSuffix(sel, ".jh-hero:first-child") && !strings.HasSuffix(sel, "+ .jh-hero") {
				t.Errorf("solo la portada pierde el relleno: %s", sel)
			}
		}
	}
}

func TestVistaPreviaAvisaDeImagenesQueNoEstan(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	src := "![logo](docs/falta.png)\n\n![si](README.md)\n\n<picture><source media=\"(prefers-color-scheme: dark)\" srcset=\"oscuro-falta.png\"><img src=\"README.md\" alt=\"x\"></picture>"
	w := e.post(t, rdPreview, url.Values{"base": {"2"}, "ruta": {"README.md"}, "contenido": {src}}, nil)
	out := body(w)
	if w.Code != 200 || !strings.Contains(out, "La imagen «docs/falta.png» (logo) todavía no está en el tronco") {
		t.Fatalf("aviso: %d %s", w.Code, out)
	}
	if strings.Contains(out, `src="/equipo/jig/crudo/@2/docs/falta.png"`) || strings.Contains(out, "oscuro-falta.png\"") {
		t.Errorf("lo que no está no se pide: %s", out)
	}
	if !strings.Contains(out, `src="/equipo/jig/crudo/@2/README.md"`) {
		t.Errorf("lo que sí está se muestra: %s", out)
	}
}

func TestEscribirElReadmeOfreceLasPlantillas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/crear/?plantilla=biblioteca")
	b := body(w)
	if w.Code != 200 || !strings.Contains(b, `value="README.md"`) || !strings.Contains(b, "jh-hero") {
		t.Fatalf("plantilla: %d", w.Code)
	}
}

func TestCopiarCodigoEnReadmeDePerfil(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	u, err := e.q.GetUserByHandle(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserProfileReadme(context.Background(), store.SetUserProfileReadmeParams{ID: u.ID, ProfileReadme: "```sh\nmake dev\n```"}); err != nil {
		t.Fatal(err)
	}
	b := body(e.get(t, "/u/ana"))
	if !strings.Contains(b, `class="bloque-copiable"`) || !strings.Contains(b, `data-copiar="make dev"`) {
		t.Fatalf("copiar: %s", b[:min(len(b), 200)])
	}
}
