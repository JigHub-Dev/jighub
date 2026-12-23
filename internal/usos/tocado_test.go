package usos

import "testing"

// Qué definiciones toca un cambio: quitadas, movidas, con otra firma y cambiadas por dentro. Lo añadido, lo privado, los
// comentarios y lo que solo cambia de sitio dentro de su paquete no cuentan.
func TestDefinicionesTocadas(t *testing.T) {
	old := `package util

func Quitada() {}

func Firma(a int) {}

func Dentro() int {
	return 1
}

// Igual no cambia: solo su vecina y sus comentarios.
func Igual() {}

func Mudada() {}

func Lejos() {}

func privada() {}
`
	new := `package util

func Nueva() {}

// Otro comentario.
func Igual() {}

func Dentro() int {
	return 2
}

func Firma(a, b int) {}

func privada() { _ = 1 }
`
	got := TouchedDefs([]Edited{
		{Path: "util/a.go", Old: []byte(old), New: []byte(new)},
		{Path: "util/b.go", New: []byte("package util\n\nfunc Mudada() {}\n")},
		{Path: "otro/c.go", New: []byte("package otro\n\nfunc Lejos() {}\n")},
		{Path: "doc.txt", Old: []byte("func Texto() {}")},
	})
	want := map[string]string{"Quitada": TouchRemoved, "Lejos": TouchMoved, "Firma": TouchSignature, "Dentro": TouchBody}
	if len(got) != len(want) {
		t.Fatalf("tocadas: %+v", got)
	}
	for _, x := range got {
		if want[x.Name] != x.What {
			t.Errorf("%s: %q, quería %q", x.Name, x.What, want[x.Name])
		}
		if x.Name == "Lejos" && x.MovedTo != "otro/c.go" {
			t.Errorf("Lejos se movió a %q", x.MovedTo)
		}
		if x.Name == "Firma" && x.NewSig == x.Sig {
			t.Errorf("Firma: %q y %q", x.Sig, x.NewSig)
		}
	}
	if got[0].Name != "Quitada" {
		t.Errorf("lo más grave delante: %+v", got[0])
	}
}
