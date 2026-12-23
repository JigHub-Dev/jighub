package secretbox

import (
	"bytes"
	"encoding/base64"
	"testing"
)

// Mientras se rota: lo de antes abre, lo nuevo sale con la actual y la anterior sola no lo abre.
func TestAnterior(t *testing.T) {
	old, current := bytes.Repeat([]byte{41}, 32), bytes.Repeat([]byte{42}, 32)
	before, err := Seal(old, "fila", []byte("valor"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(current, "fila", before); err == nil {
		t.Fatal("sin declarar la anterior no debería abrir")
	}
	b64 := base64.StdEncoding.EncodeToString
	if err := DeclararAnterior(b64(current), b64(old)); err != nil {
		t.Fatal(err)
	}
	if plain, err := Open(current, "fila", before); err != nil || string(plain) != "valor" {
		t.Fatalf("lo de antes: %v", err)
	}
	if _, err := OpenStrict(current, "fila", before); err == nil {
		t.Fatal("OpenStrict no mira la anterior")
	}
	if _, err := Open(current, "otra fila", before); err == nil {
		t.Fatal("el dato asociado sigue contando")
	}
	after, err := Seal(current, "fila", []byte("nuevo"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(old, "fila", after); err == nil {
		t.Fatal("lo nuevo no se abre con la anterior")
	}
	for _, bad := range [][2]string{{"", b64(old)}, {b64(current), b64(current)}, {b64(current), "corta"}} {
		if DeclararAnterior(bad[0], bad[1]) == nil {
			t.Errorf("debería rechazarse %d/%d caracteres", len(bad[0]), len(bad[1]))
		}
	}
	if err := DeclararAnterior("", ""); err != nil {
		t.Fatal(err)
	}
}
