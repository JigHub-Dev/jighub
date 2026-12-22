package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/md"
	"jighub/internal/web/ui"
)

// Un README que salió como texto porque no había hueco no se guarda: llenar los huecos no envenena la página de nadie.
func TestElPintadoSinHuecoNoSeGuarda(t *testing.T) {
	c := newCache(10)
	loads := 0
	load := func() (string, error) {
		loads++
		if loads == 1 {
			return "<p>ocupado</p>", md.ErrBusy
		}
		return "<p>bien</p>", nil
	}
	if _, err := memo(c, "md:x", forever, load); err == nil {
		t.Fatal("el primero debía decir que no había hueco")
	}
	for range 2 {
		if out, err := memo(c, "md:x", forever, load); err != nil || out != "<p>bien</p>" {
			t.Fatalf("%q %v", out, err)
		}
	}
	if loads != 2 {
		t.Fatalf("cargas: %d", loads)
	}
}

// Un README sin sitio se vuelve a pedir una vez: el disparador va fuera de lo que cambia, así que no se repite.
func TestElReadmeSinSitioSeVuelveAPedirUnaVez(t *testing.T) {
	for html, waiting := range map[string]bool{"<p data-espera>ocupado</p>": true, "<p>bien</p>": false} {
		var b strings.Builder
		if err := ui.Readme(html).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		if strings.Count(out, `id="lectura-readme"`) != 1 || strings.Contains(out, `hx-trigger="load delay:2s"`) != waiting {
			t.Fatalf("%q: %s", html, out)
		}
		if i := strings.Index(out, "hx-get"); i >= 0 && i < strings.LastIndex(out, "</div></div>") {
			t.Fatalf("el disparador va dentro: %s", out)
		}
	}
}
