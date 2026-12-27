package web

import (
	"context"
	"jighub/internal/web/vistas/vcomunidad"
	"strings"
	"testing"
)

// Lo que sale por la API es la misma ayuda de la web: con su texto, sin huecos sin rellenar.
func TestAyudaParaLaAPI(t *testing.T) {
	h := helpDocs()
	src := helpSource(func(context.Context) *vcomunidad.Help { return h })
	ctx := context.Background()
	if got := src.Search(ctx, ""); len(got) != len(h.Pages) || got[0].Body != "" {
		t.Fatalf("índice: %d de %d", len(got), len(h.Pages))
	}
	if got := src.Search(ctx, "token agente"); len(got) == 0 || got[0].Snippet == "" {
		t.Errorf("búsqueda: %+v", got)
	}
	for _, p := range h.Pages {
		d, ok := src.Page(ctx, p.Slug)
		if !ok || strings.TrimSpace(d.Body) == "" {
			t.Errorf("%s: sin texto", p.Slug)
		}
		if strings.Contains(d.Body, "{{terminal") {
			t.Errorf("%s: queda un hueco sin rellenar", p.Slug)
		}
	}
	if _, ok := src.Page(ctx, "no-existe"); ok {
		t.Error("una página que no hay")
	}
}

// Las páginas que se adaptan a la instalación también llegan con el nombre del programa puesto.
func TestAyudaAdaptadaSinHuecosDeTerminal(t *testing.T) {
	for _, st := range []helpState{{Cloud: true}, {}, {Remote: true, photo: true, migrateOpen: true}} {
		h, err := installHelp(helpDocs(), st, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range h.Pages {
			if strings.Contains(p.HTML, "{{terminal") {
				t.Errorf("%+v: %s enseña «{{terminal}}»", st, p.Slug)
			}
		}
	}
}
