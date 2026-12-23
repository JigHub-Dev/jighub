package analysis

import (
	"errors"
	"strings"
	"testing"
)

// El rechazo por los topes del proyecto sigue siendo ErrLimit y dice cuánto quedaría, los topes y qué hacer.
func TestElTopeDiceQueHacer(t *testing.T) {
	err := limitError([]Report{{Kind: KindSARIF, Results: 7, Bytes: MaxBytes}, {Kind: KindCoverage, Results: 3, Bytes: 1}})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("no es ErrLimit: %v", err)
	}
	for _, want := range []string{"2 informes (tope 200)", "7 resultados (tope 100000)", "65 MiB (tope 64)", "jh analisis borrar"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("falta %q en %q", want, err.Error())
		}
	}
}
