package openapi

import "testing"

func TestEspecificacionConClavesRepetidas(t *testing.T) {
	if _, err := Parse([]byte("openapi: 3.0.0\nopenapi: 3.0.0\ninfo:\n  title: a\n  version: '1'\npaths: {}\n")); err == nil {
		t.Fatal("tenía que rechazarla")
	}
}
