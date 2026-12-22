package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/config"
)

const (
	colorDiffCambio = "/equipo/jig/cambio/2/diff.json?color=1&archivo=a.go"
	colorDiffRango  = "/equipo/jig/diff-rango/@1..@2?color=1&archivo=big.go"
)

func conColorDeDiff(c *config.Config) { c.DiffColor = true }

// propuestaConCodigo crea la propuesta 1, con un archivo de código, para mirar el color de su diff.
func propuestaConCodigo(t *testing.T, e *env) string {
	t.Helper()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una función"}, "modo": {"archivo"}, "ruta": {"f.go", "", ""}, "contenido": {"package x\n\nfunc F() string { return \"<b>\" }\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %s", w.Code, body(w))
	}
	return "/equipo/jig/propuestas/1/diff.json?v=1&color=1&archivo=f.go"
}

// El color de un archivo llega aparte: solo largos y clases, una entrada por línea del diff, en los tres diffs de la isla.
func TestDiffColour(t *testing.T) {
	e := newEnv(t, conColorDeDiff)
	e.login(t)
	runs := regexp.MustCompile(`^(\d+(k|m|kt|nf|nb|s|c|o)? ?)*$`)
	colour := func(t *testing.T, url string) (hl []string, cache string) {
		t.Helper()
		w := e.get(t, url)
		var out struct{ Hl []string }
		if w.Code != http.StatusOK || json.Unmarshal([]byte(body(w)), &out) != nil {
			t.Fatalf("%s: %d %s", url, w.Code, body(w))
		}
		for _, l := range out.Hl {
			if !runs.MatchString(l) {
				t.Errorf("%s: tramos con algo más que largos y clases: %q", url, l)
			}
		}
		return out.Hl, w.Header().Get("Cache-Control")
	}
	for _, url := range []string{colorDiffCambio, colorDiffRango} {
		if hl, _ := colour(t, url); len(hl) == 0 {
			t.Errorf("%s: sin color", url)
		}
	}
	// Sin color (un archivo que el diff no toca) se contesta igual y no se guarda.
	if hl, cache := colour(t, "/equipo/jig/cambio/2/diff.json?color=1&archivo=no-esta.go"); hl != nil || cache != "no-store" {
		t.Errorf("archivo que no está: %q %q", hl, cache)
	}
	// El diff sin color sigue igual.
	if b := body(e.get(t, "/equipo/jig/cambio/2/diff.json")); strings.Contains(b, `"hl"`) || !strings.Contains(b, `"path":"a.go"`) {
		t.Errorf("diff.json: %.200s", b)
	}
	// El montaje de la isla dice que puede pedirlo.
	if b := body(e.get(t, "/equipo/jig/cambio/2/archivos")); !strings.Contains(b, `data-sintaxis="1"`) {
		t.Error("el montaje no dice que hay color")
	}

	prop := propuestaConCodigo(t, e)
	if hl, _ := colour(t, prop); len(hl) == 0 {
		t.Error("propuesta: sin color")
	}
}

// Sin JIGHUB_DIFF_COLOR (lo normal) la isla no lo pide, y quien lo pida no recibe color en ninguno de los tres diffs.
func TestDiffColourOff(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/cambio/2/archivos"))
	if !strings.Contains(b, `data-island="diff"`) || strings.Contains(b, "data-sintaxis") {
		t.Error("el montaje: se esperaba la isla sin color")
	}
	for _, url := range []string{colorDiffCambio, colorDiffRango, propuestaConCodigo(t, e)} {
		w := e.get(t, url)
		if got := strings.TrimSpace(body(w)); w.Code != http.StatusOK || got != `{"hl":null}` || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %q %.200s", url, w.Code, w.Header().Get("Cache-Control"), got)
		}
	}
}
