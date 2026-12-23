package usos

import "testing"

// Para revisar cuenta todo: lo privado y lo nuevo. Una privada que aparece distinta en otro paquete no se da por movida.
func TestTodasLasDefiniciones(t *testing.T) {
	old := `package util

func Igual() {}

func privada() {}

func mudada() { _ = 1 }

type T struct{}

func (T) M() int { return 1 }
`
	now := `package util

func Igual() {}

type T struct{}

func (T) M() int { return 2 }

func nueva() {}
`
	files := []Edited{
		{Path: "util/a.go", Old: []byte(old), New: []byte(now)},
		{Path: "util/b.go", New: []byte("package util\n\nfunc mudada() { _ = 1 }\n")},
		{Path: "otro/c.go", New: []byte("package otro\n\nfunc privada() { _ = 9 }\n")},
	}
	touched, added := AllDefs(files)
	want := map[string]string{"privada": TouchRemoved, "M": TouchBody}
	if len(touched) != len(want) {
		t.Fatalf("tocadas: %+v", touched)
	}
	for _, x := range touched {
		if want[x.Name] != x.What {
			t.Errorf("%s: %q, quería %q", x.Name, x.What, want[x.Name])
		}
		if x.Name == "M" && (x.NewLine != 7 || !x.Public || x.Scope != "T") {
			t.Errorf("M: %+v", x)
		}
	}
	got := map[string]string{}
	for _, x := range added {
		if x.What != TouchAdded || x.Line != 0 || x.NewLine == 0 {
			t.Errorf("añadida: %+v", x)
		}
		got[x.Path] = x.Name
	}
	if len(added) != 2 || got["util/a.go"] != "nueva" || got["otro/c.go"] != "privada" {
		t.Errorf("añadidas: %+v", added)
	}
	// Lo de «a quién afecta fuera» no cambia: solo lo público y sin lo añadido.
	if public := TouchedDefs(files); len(public) != 1 || public[0].Name != "M" || public[0].MovedTo != "" {
		t.Errorf("públicas: %+v", public)
	}
}
