package campoerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// El dato viaja por encima de los envoltorios y no cambia ni el texto ni lo que ven errors.Is y As.
func TestConNoCambiaElError(t *testing.T) {
	base := errors.New("el título no vale")
	err := fmt.Errorf("%w («x»)", Con(base, Dato{Field: "title", Max: 200}))
	if !errors.Is(err, base) || err.Error() != "el título no vale («x»)" {
		t.Fatalf("error: %v", err)
	}
	if d, ok := De(err); !ok || d.Field != "title" || d.Max != 200 {
		t.Fatalf("dato: %+v %v", d, ok)
	}
	if _, ok := De(base); ok {
		t.Fatal("un error sin dato no da ninguno")
	}
}

// La nota solo se escribe cuando el mensaje no nombra ya el campo.
func TestNota(t *testing.T) {
	for _, c := range []struct{ msg, detalles, quiere string }{
		{"El título no vale.", `{"field":"title","min":1,"max":200}`, "Campo: title (admite: mínimo 1; máximo 200)."},
		{"Estado desconocido.", `{"field":"state","allowed":["open","closed"]}`, "Campo: state (admite: open, closed)."},
		{"state debe ser open o closed.", `{"field":"state","allowed":["open","closed"]}`, ""},
		{"El campo «title» no vale.", `{"field":"title"}`, ""},
		{"No se puede.", `{"permission":"x"}`, ""},
		{"No se puede.", ``, ""},
	} {
		if got := Nota(c.msg, json.RawMessage(c.detalles)); got != c.quiere {
			t.Errorf("%q %s: %q, quería %q", c.msg, c.detalles, got, c.quiere)
		}
	}
}
