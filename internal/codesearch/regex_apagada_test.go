package codesearch_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/codesearch"
	"jighub/internal/histtexto"
)

// Apagadas, no se compila ninguna expresión, tampoco la de «quién puso o quitó»; el texto sigue buscándose.
func TestExpresionesApagadas(t *testing.T) {
	codesearch.SetRegexOff(true)
	t.Cleanup(func() { codesearch.SetRegexOff(false) })
	var bad *codesearch.SyntaxError
	if _, err := codesearch.CompileFor(context.Background(), codesearch.Options{Pattern: "a+", Regex: true}); !errors.As(err, &bad) {
		t.Errorf("búsqueda: %v", err)
	}
	if _, err := histtexto.Regex(context.Background(), "abc+"); !errors.As(err, &bad) {
		t.Errorf("historia: %v", err)
	}
	if codesearch.RegexOn() {
		t.Error("RegexOn")
	}
}
