package md

import (
	"context"
	"regexp"
	"testing"
)

// atributosHTMX busca un atributo de htmx dentro de una etiqueta (el texto escapado de la persona no cuenta).
var atributosHTMX = regexp.MustCompile(`(?i)<[^<>]*[\s/"'](data-)?(hx|sse|ws)-[a-z]`)

func TestUserMarkdownNeverCarriesHTMXAttributes(t *testing.T) {
	const ataque = `<div hx-get="/x" hx-trigger="load" data-hx-post="/ajustes/tokens" sse-connect="/e" ws-connect="/w" hx-on:click="x()">uno</div>

<a href="#a" HX-BOOST="true" data-HX-on::load="x" data-island="vivo-sse" data-vivo-sse="/x">dos</a>

<img src="a.png" hx-swap-oob="true"/hx-get="/y">

<details open hx-preserve><summary sse-swap="m">tres</summary></details>

[enlace](/x){hx-get="/x"}

# título {hx-get="/x"}

<p title='"><b hx-get=/x>'>cuatro</p>
`
	o := HTMLOptions{FileBase: "/e/p/archivo/@1", RawBase: "/e/p/crudo/@1"}
	salidas := map[string]func() (string, error){
		"Render":     func() (string, error) { return Render(context.Background(), []byte(ataque)) },
		"RenderRich": func() (string, error) { return RenderRich([]byte(ataque), nil) },
		"Readme":     func() (string, error) { return RenderReadme([]byte(ataque), o) },
	}
	for name, f := range salidas {
		out, err := f()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// El title de una persona conserva su texto, escapado: se mira sin él.
		limpio := regexp.MustCompile(`title="[^"]*"`).ReplaceAllString(out, "")
		if atributosHTMX.MatchString(limpio) {
			t.Errorf("%s deja pasar atributos de htmx:\n%s", name, out)
		}
	}
}
