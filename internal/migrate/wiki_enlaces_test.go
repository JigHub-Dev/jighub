package migrate

import (
	"context"
	"slices"
	"testing"
)

func TestWikiTitlesDoNotCollide(t *testing.T) {
	got := wikiTitles([]SourcePage{{Path: "home", Title: "home"}, {Path: "uso/instalar", Title: "instalar"},
		{Path: "dev/instalar", Title: "instalar"}, {Path: "Otra-Pagina", Title: ""}})
	want := []string{"home", "instalar", "dev - instalar", "Otra Pagina"}
	if !slices.Equal(got, want) {
		t.Fatalf("títulos = %q", got)
	}
}

func TestWikiLinksPointHere(t *testing.T) {
	known := map[string]string{"home": "home", "guia/instalar": "Instalar", "otra-pagina": "Otra Pagina"}
	for _, c := range []struct{ from, in, want string }{
		{"home", "[a](Otra-Pagina)", "[a](otra-pagina)"},
		{"home", "[a](Otra-Pagina.md#uso)", "[a](otra-pagina#uso)"},
		{"guia/indice", "[a](instalar)", "[a](instalar)"},
		{"home", "[a](/acme/app/-/wikis/guia/instalar)", "[a](instalar)"},
		{"home", "[[Otra Pagina]]", "[[Otra Pagina]]"},
		{"home", "[[cómo se instala|guia/instalar]]", "[[Instalar|cómo se instala]]"},
		// Lo de fuera, lo desconocido y el código no se tocan.
		{"home", "[a](https://ejemplo.test/home) [b](no-existe) [c](/issues/1)", "[a](https://ejemplo.test/home) [b](no-existe) [c](/issues/1)"},
		{"home", "`[a](Otra-Pagina)`", "`[a](Otra-Pagina)`"},
	} {
		got, err := rewriteWiki(context.Background(), c.in, c.from, known)
		if err != nil || got != c.want {
			t.Errorf("desde %s: %q -> %q (%v), quería %q", c.from, c.in, got, err, c.want)
		}
	}
}
