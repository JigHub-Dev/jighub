package web

import (
	"context"
	"strings"
	"testing"
)

// Cada línea del texto tiene sus tramos, con las clases cortas del diff; de un archivo sin lenguaje no hay color.
func TestColorDelEditor(t *testing.T) {
	hl := colourText(context.Background(), "a.go", "package a\n\n// hola")
	if len(hl) != 3 || !strings.HasPrefix(hl[0], "7k") || hl[1] != "" || hl[2] != "7c" {
		t.Fatalf("%q", hl)
	}
	if got := colourText(context.Background(), "LEEME", "hola"); got != nil {
		t.Fatalf("%q", got)
	}
}
