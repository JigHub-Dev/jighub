package issueimport

import (
	"testing"

	"jighub/internal/issues"
)

func TestCSVEstadosDeLaDescarga(t *testing.T) {
	for text, reason := range map[string]string{"Cerrado · resuelto": issues.Resolved, "Cerrado · no se hará": issues.NotPlanned,
		"Cerrado · duplicado": issues.NotPlanned, "Cerrado · duplicado de #3": issues.NotPlanned} {
		if open, why, known := csvState(text); open || !known || why != reason {
			t.Errorf("csvState(%q) = %v %q %v", text, open, why, known)
		}
	}
	// La comilla solo se quita delante de lo que la descarga protege.
	for in, want := range map[string]string{"'=1+1": "=1+1", "'-x": "-x", "'hola'": "'hola'", "'": "'", "": ""} {
		if got := csvUnquote(in); got != want {
			t.Errorf("csvUnquote(%q) = %q", in, got)
		}
	}
}
