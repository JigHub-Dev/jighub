package live

import (
	"testing"

	"jighub/internal/jigd"
)

// Una foto de un agente no puede salir como cambio del tronco: Inicio y Avisos se volverían a pedir cada pocos segundos.
func TestSoloCarpetas(t *testing.T) {
	st := &projState{}
	agent := "ana"
	f := jigd.Folders{Tip: 3, Folders: []jigd.Folder{{Folder: "a-01", State: "busy", Agent: &agent}}}
	for _, step := range []struct {
		name    string
		change  func()
		kind    string
		changed bool
	}{
		{"primera lectura", func() {}, "estado", true},
		{"nada", func() {}, FoldersOnly, false},
		{"una foto", func() { f.Folders[0].Photos++ }, FoldersOnly, true},
		{"entra un cambio", func() { f.Tip++ }, "estado", true},
		{"a verificar", func() { f.Trunk.Verifying = true }, "estado", true},
	} {
		step.change()
		if kind, changed := st.screens(f); changed != step.changed || changed && kind != step.kind {
			t.Errorf("%s: %q %v, se esperaba %q %v", step.name, kind, changed, step.kind, step.changed)
		}
	}
}
