package md

import (
	"errors"
	"strings"
	"testing"
)

// Una pintada que no dibuja las fórmulas (visita sin sesión) lleva aviso, las deja como texto y conserva el resto del formato.
func TestFormulasSinDibujarAvisan(t *testing.T) {
	defer func(f func() bool) { mathCut = f }(mathCut)
	mathCut = func() bool { return true }
	for name, render := range map[string]func([]byte) (string, error){
		"README":     func(src []byte) (string, error) { return renderReadmeHere(src, HTMLOptions{}) },
		"comentario": func(src []byte) (string, error) { return renderRichWithHere(src, nil, RichOptions{}) },
	} {
		page, err := pageOf(render([]byte("# Título\n\n$x^2$\n\n```math\ny_1\n```\n")))
		out, derr := page.result()
		if err != nil || !errors.Is(derr, errUndrawn) || !errors.Is(derr, ErrNoColor) {
			t.Fatalf("%s: %v %v", name, err, derr)
		}
		if !strings.HasPrefix(out, undrawnNotice) || strings.Contains(out, "<math") || !strings.Contains(out, "x^2") || !strings.Contains(out, "y_1") || !strings.Contains(out, "<h2") {
			t.Errorf("%s: %s", name, out)
		}
	}
	mathCut = func() bool { return false }
	if out, err := renderReadmeHere([]byte("$x^2$\n"), HTMLOptions{}); err != nil || strings.Contains(out, undrawnNotice) {
		t.Errorf("sin corte: %v %s", err, out)
	}
}
