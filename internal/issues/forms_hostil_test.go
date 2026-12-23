package issues

import "testing"

// Un formulario con claves repetidas se rechaza con sus problemas, sin decodificarlo en datos.
func TestFormularioConClavesRepetidas(t *testing.T) {
	_, problems := ParseForm("a", []byte("name: a\nname: b\nbody:\n  - type: input\n    id: x\n    label: A\n"))
	if len(problems) == 0 {
		t.Fatal("tenía que dar problemas")
	}
}
