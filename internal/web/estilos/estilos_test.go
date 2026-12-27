package estilos

import (
	"strings"
	"testing"

	"jighub/internal/web/static"
)

func TestParaEligeSinPerderNada(t *testing.T) {
	const (
		cara   = `@font-face{font-family:x}:root{--a:1}`
		ab     = `.a,.b .c{x:1}`
		no     = `.a:not(.z){x:2}`
		papel  = `@media print{.d{x:3}}`
		id     = `#uno>.a{x:4}`
		escape = `.w\:2{x:5}`
		atr    = `[data-x="."] .a{x:6}`
		claves = `@keyframes k{0%{x:0}to{x:1}}`
		es     = `.e:is(.f,.g){x:7}`
		llave  = `a[href$="}"]{x:8}`
		hoja   = cara + ab + no + papel + id + escape + atr + claves + es + llave
	)
	for html, quiero := range map[string]string{
		``:                       cara + escape + claves + llave,
		`<p class="b">`:          cara + escape + claves + llave,
		`<p class="c b" id="">`:  cara + ab + escape + claves + llave,
		`<p class="a d e">`:      cara + ab + no + papel + escape + atr + claves + es + llave,
		`<p id="uno" class="a">`: cara + ab + no + id + escape + atr + claves + llave,
	} {
		if sale := string(Leer(hoja).Para([]byte(html))); sale != quiero {
			t.Errorf("%q:\n sale   %s\n quiero %s", html, sale, quiero)
		}
	}
}

// Lo que añade un guion al cargar lleva su regla aunque el HTML aún no traiga la clase.
func TestParaCuentaLoQuePonenLosGuiones(t *testing.T) {
	h := Leer(`.f>.pliegue{x:1}.prosa .md-ancla{x:2}.otra{x:3}`)
	for html, quiero := range map[string]string{`<p class="f">`: `.f>.pliegue{x:1}`, `<p class="prosa">`: `.prosa .md-ancla{x:2}`} {
		if sale := string(h.Para([]byte(html))); sale != quiero {
			t.Errorf("%q: sale %s, quiero %s", html, sale, quiero)
		}
	}
}

// Con todas las clases e ids presentes sale app.css entera: leerla no pierde ni reordena ninguna regla.
func TestAppCSSEnteraVuelveIgual(t *testing.T) {
	css, err := static.Leer("app.css")
	if err != nil {
		t.Fatal(err)
	}
	h := Leer(string(css))
	var todo strings.Builder
	var junta func([]nodo)
	junta = func(nodos []nodo) {
		for _, n := range nodos {
			for _, s := range n.pide {
				for _, x := range s {
					atributo := "class"
					if x[0] == '#' {
						atributo = "id"
					}
					todo.WriteString("<p " + atributo + `="` + x[1:] + `">`)
				}
			}
			junta(n.hijos)
		}
	}
	junta(h.nodos)
	sin := strings.NewReplacer("\n", "")
	sale, quiero := sin.Replace(string(h.Para([]byte(todo.String())))), sin.Replace(string(css))
	if sale != quiero {
		i := 0
		for i < min(len(sale), len(quiero)) && sale[i] == quiero[i] {
			i++
		}
		t.Fatalf("distinta en el byte %d: %.80q, en la hoja %.80q", i, sale[i:], quiero[i:])
	}
}
