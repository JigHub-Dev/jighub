package deployments

import (
	"errors"
	"testing"

	"jighub/internal/campoerr"
)

// El «no» con campo sigue siendo un error de despliegues.
func TestElNoDeUnDespliegueTraeSuCampo(t *testing.T) {
	err := atField(invalid("La nota admite %d caracteres como mucho.", MaxText), badNote)
	var e *Error
	if d, ok := campoerr.De(err); !ok || d.Field != "note" || !errors.As(err, &e) || e.Kind != KindInvalid {
		t.Errorf("%+v %v %v", d, ok, err)
	}
}
