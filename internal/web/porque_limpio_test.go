package web

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/fuentes"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func TestTextoLimpio(t *testing.T) {
	for in, want := range map[string]string{
		"| [`internal/calc`](internal/calc/calc.go) | Evalúa **expresiones** |": "internal/calc · Evalúa expresiones",
		"## Uso de [la calculadora][calc]":                                      "Uso de la calculadora",
		"- [x] ver ![el dibujo](d.png \"dibujo\")":                              "ver el dibujo",
		"|---|:--|":                       "",
		"> llama a Evaluar(expr) con a_b": "llama a Evaluar(expr) con a_b",
	} {
		if got := textoLimpio(in); got != want {
			t.Errorf("textoLimpio(%q) = %q, se esperaba %q", in, got, want)
		}
	}
}

// Cada cambio se cuenta una vez: la nota va con su cambio, y lo que se intentó y no quedó recoge el cambio y su reversión.
func TestPorqueNoCuentaDosVeces(t *testing.T) {
	var vm vcodigo.PorqueVM
	(&Server{}).porqueFill(context.Background(), &vm, vbase.ProjectRef{}, fuentes.Respuesta{Objetivo: fuentes.Objetivo{Path: "a.go", Tx: 9},
		Fuentes: []fuentes.Fuente{
			{Clase: fuentes.Cambio, Relacion: fuentes.EscribioLineas, Ref: "@4", Texto: "el porqué"},
			{Clase: fuentes.Nota, Relacion: fuentes.EscribioLineas, Ref: "@4", Texto: "una nota"},
			{Clase: fuentes.Cambio, Relacion: fuentes.TocoArchivo, Ref: "@6", Deshace: "@5"},
			{Clase: fuentes.Cambio, Relacion: fuentes.TocoArchivo, Ref: "@5", Titulo: "en memoria", Texto: "leer menos"},
			{Clase: fuentes.Intentado, Relacion: fuentes.TocoArchivo, Ref: "@5", Titulo: "en memoria leer menos", Texto: "precios viejos (revierte @5)"},
			{Clase: fuentes.Cambio, Relacion: fuentes.TocoArchivo, Ref: "@3"},
			{Clase: fuentes.Doc, Relacion: fuentes.MencionaNombre, Ref: "docs/a.md"},
		}})
	var got []string
	for _, g := range vm.Grupos {
		for _, f := range g.Fuentes {
			got = append(got, strings.Join([]string{f.Ref, f.Notas, f.Buscaba}, "|"))
			if f.Ref == "@5" && (f.Titulo != "en memoria" || f.Texto != "precios viejos") {
				t.Errorf("intento: %q %q", f.Titulo, f.Texto)
			}
		}
	}
	// Lo que solo tocó el archivo va detrás de los documentos.
	if want := []string{"@4|una nota|", "@5||leer menos", "docs/a.md||", "@3||"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	// Los enlaces de lo copiado llevan al mismo sitio que los del panel.
	vm.Grupos = []vcodigo.PorqueGrupo{{Fuentes: []vcodigo.PorqueFuente{{URL: "/a/b/archivo/x.md?fuente=1#L3"}}}}
	if text := (&Server{}).porqueCopia(context.Background(), vbase.ProjectRef{}, "a.go", vm); !strings.Contains(text, "/a/b/archivo/x.md?fuente=1#L3\n") {
		t.Errorf("%q", text)
	}
}
