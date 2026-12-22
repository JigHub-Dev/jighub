package secretbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSealOpen(t *testing.T) {
	master := bytes.Repeat([]byte{7}, 32)
	sealed, err := Seal(master, "fila-1", []byte("secreto"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secreto")) {
		t.Fatal("el texto cifrado contiene el secreto en claro")
	}
	got, err := Open(master, "fila-1", sealed)
	if err != nil || string(got) != "secreto" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if _, err := Open(master, "fila-2", sealed); err == nil {
		t.Fatal("abrió con otro aad")
	}
	if _, err := Open(bytes.Repeat([]byte{8}, 32), "fila-1", sealed); err == nil {
		t.Fatal("abrió con otra clave maestra")
	}
	if _, err := Open(master, "fila-1", sealed[:5]); err == nil {
		t.Fatal("abrió un valor truncado")
	}
}

func TestLoadMasterKey(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadMasterKey("", dir)
	if err != nil || len(a) != 32 {
		t.Fatalf("primera carga: %v", err)
	}
	b, err := LoadMasterKey("", dir)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("la clave no persiste entre cargas")
	}
	if st, _ := os.Stat(filepath.Join(dir, "secret.key")); st == nil || st.Mode().Perm() != 0o600 {
		t.Fatal("secret.key debe tener permisos 0600")
	}
	if _, err := LoadMasterKey("no-es-base64", ""); err == nil {
		t.Fatal("aceptó una clave inválida")
	}
}
