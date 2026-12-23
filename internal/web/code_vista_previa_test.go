package web_test

import (
	"strings"
	"testing"
)

const vpCuaderno = `{
 "cells": [
  {"cell_type": "markdown", "metadata": {}, "source": ["# Hola\n", "<script>alert(1)</script>"]},
  {"cell_type": "code", "execution_count": 1, "metadata": {}, "source": ["print(1)"],
   "outputs": [{"output_type": "display_data", "metadata": {}, "data": {"text/html": "<img src=x onerror=alert(2)>"}}]}
 ],
 "metadata": {},
 "nbformat": 4,
 "nbformat_minor": 5
}
`

// Las tablas, los mapas y los cuadernos se ven al escribir, sin HTML activo y sin escribir en jig.
func TestVistaPreviaDeTablaMapaYCuaderno(t *testing.T) {
	e, toy := newEdEnv(t)
	cases := []struct {
		path, content string
		want          []string
	}{
		{"datos.csv", "nombre,nota\nana,<img src=x onerror=alert(1)>\n", []string{"tabla-datos", "ana"}},
		{"datos.tsv", "a\tb\n1\t2\n", []string{"tabla-datos"}},
		{"m.geojson", `{"type":"Feature","properties":{"name":"<script>x</script>"},"geometry":{"type":"Point","coordinates":[1,2]}}`, []string{"mapa-dibujo", "geo-punto"}},
		{"n.ipynb", vpCuaderno, []string{"nb-celda", "Hola", "Las salidas HTML no se muestran"}},
	}
	for _, c := range cases {
		b := expect(t, e.postForm(t, rdPreview, rdForm(c.path, c.content)), 200, c.want...)
		for _, bad := range []string{"<script", "<img src=x", "<html", "?fuente=1"} {
			if strings.Contains(b, bad) {
				t.Errorf("%s: la vista previa no debe llevar %q: %s", c.path, bad, b)
			}
		}
	}
	for _, path := range []string{"datos.csv", "m.geojson", "n.ipynb"} { // vacío no es un error
		if b := expect(t, e.postForm(t, rdPreview, rdForm(path, "")), 200); b != "" {
			t.Errorf("%s vacío: %q", path, b)
		}
		expect(t, e.postForm(t, rdPreview, rdForm(path, strings.Repeat("a", 512<<10+1))), 413, "512 KiB")
	}
	expect(t, e.postForm(t, rdPreview, rdForm("m.geojson", "{")), 422, "Todavía no se puede dibujar")
	expect(t, e.postForm(t, rdPreview, rdForm("n.ipynb", "{")), 422, "como cuaderno")
	if n := toy.lands(); n != 0 {
		t.Errorf("la vista previa no debe escribir en jig: %d", n)
	}
}

// «Cambios» de un cuaderno o una tabla enseña además la comparación por celdas, escapada, antes de guardar.
func TestVistaPreviaDeCambiosPorCeldas(t *testing.T) {
	e, toy := newEdEnv(t)
	b := expect(t, e.postForm(t, "/equipo/jig/editar", edForm("cambios", 2, "", "", "n.ipynb", vpCuaderno, "")), 200,
		"Por celdas", "2 añadidas", "Por líneas")
	if strings.Contains(b, "<script>alert(1)") {
		t.Error("la comparación por celdas va escapada")
	}
	if b := body(e.postForm(t, "/equipo/jig/editar", edForm("cambios", 2, "", "", "x.go", "package x\n", ""))); strings.Contains(b, "Por celdas") {
		t.Error("un .go no se compara por celdas")
	}
	// Sin JavaScript, «Vista previa» pinta la tabla en la misma página.
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("vista", 2, "", "", "t.csv", "a,b\n1,2\n", "")), 200, "tabla-datos", "data-vista-salida hx-disable")
	if n := toy.lands(); n != 0 {
		t.Errorf("ver no escribe en jig: %d", n)
	}
}
