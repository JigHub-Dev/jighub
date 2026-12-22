package issues

import (
	"errors"
	"testing"
)

// Una cuenta ajena al proyecto se niega con el mismo error de siempre y no pasa a ser un «agente» con su nombre.
func TestErrorDeCuentaAjena(t *testing.T) {
	if !errors.Is(errOutsider, ErrAssignee) || errors.Is(ErrAssignee, errOutsider) {
		t.Fatal("errOutsider es un ErrAssignee distinguible")
	}
}
