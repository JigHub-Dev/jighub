package celdas

import "testing"

func TestDondeEmpiezaCadaCeldaYFila(t *testing.T) {
	nb := []byte(`{"nbformat": 4, "metadata": {"cells": []},
 "cells": [
  {"cell_type": "markdown", "source": ["# Título\n", "texto"]},
  {
   "cell_type": "code",
   "source": "\n\nprint(2)",
   "outputs": []
  }
 ]
}`)
	// La segunda fila ocupa dos líneas y hay una en blanco: la tercera empieza en la línea 6.
	csv := []byte("\xef\xbb\xbfid,nota\n1,a\n2,\"b\nc\"\n\n3,d\n")
	for _, c := range []struct {
		file string
		data []byte
		n    int
		line int
		text string
	}{
		{"a.ipynb", nb, 1, 3, "# Título"},
		{"a.ipynb", nb, 2, 4, "print(2)"},
		{"t.csv", csv, 1, 2, "1 | a"},
		{"t.csv", csv, 2, 3, "2 | b c"},
		{"t.csv", csv, 3, 6, "3 | d"},
		{"t.tsv", []byte("a\tb\n1\t2\n"), 1, 2, "1 | 2"},
		{"a.ipynb", nb, 3, 0, ""},
		{"a.ipynb", nb, 0, 0, ""},
		{"t.csv", csv, 4, 0, ""},
		{"a.go", []byte("package a\n"), 1, 0, ""},
		{"a.ipynb", []byte("no es JSON"), 1, 0, ""},
	} {
		line, text, ok := Locate(c.file, c.data, c.n)
		if line != c.line || text != c.text || ok != (c.line > 0) {
			t.Errorf("%s %d: línea %d, %q, %v; se esperaba %d, %q", c.file, c.n, line, text, ok, c.line, c.text)
		}
	}
}
