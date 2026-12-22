package md

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Los casos son los mismos que busca el navegador en web/test/ancla.test.mjs: aquí, el id de cada encabezado y el href de cada
// enlace que pintan la wiki y un README.
func TestAnclasConTilde(t *testing.T) {
	b, err := os.ReadFile("testdata/anclas.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Titulos, IDs []string
		Casos        []struct{ Enlace, Wiki, Readme string }
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	var doc strings.Builder
	for _, k := range c.Casos {
		doc.WriteString("[x](" + k.Enlace + ")\n\n")
	}
	for _, h := range c.Titulos {
		doc.WriteString("## " + h + "\n\n")
	}
	wiki, err := renderRichWithHere([]byte(doc.String()), nil, RichOptions{Wiki: &WikiLinks{Base: "/w"}})
	if err != nil {
		t.Fatal(err)
	}
	readme, err := renderReadmeHere([]byte(doc.String()), HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	todos := func(re, html string) (out []string) {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(html, -1) {
			out = append(out, m[1])
		}
		return out
	}
	for name, html := range map[string]string{"wiki": wiki, "readme": readme} {
		var want []string
		for _, k := range c.Casos {
			if name == "wiki" {
				want = append(want, k.Wiki)
			} else {
				want = append(want, k.Readme)
			}
		}
		if got := todos(`<a href="([^"]*)"`, html); !slices.Equal(got, want) {
			t.Errorf("%s: enlaces\n%q\nquería\n%q", name, got, want)
		}
		if got := todos(`<h3 id="([^"]*)"`, html); !slices.Equal(got, c.IDs) {
			t.Errorf("%s: ids %q, quería %q", name, got, c.IDs)
		}
	}
}

// El tope del ancla de un README cuenta letras, no los «%C3%B3» con los que llega cada tilde.
func TestAnclaLargaConTildes(t *testing.T) {
	ancla := strings.Repeat("sección-", 12) + "fin" // 99 letras, 159 caracteres ya codificada
	out, err := renderReadmeHere([]byte("[x](#"+ancla+")"), HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `href="#u-`+strings.Repeat("secci%C3%B3n-", 12)+`fin"`) {
		t.Errorf("el enlace largo con tildes se perdió: %s", out)
	}
	out, err = renderReadmeHere([]byte("[x](#"+strings.Repeat("a", maxID+1)+")"), HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `href="#"`) {
		t.Errorf("un ancla más larga que el tope no se corta: %s", out)
	}
}
