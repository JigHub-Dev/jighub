package web

import "testing"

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
