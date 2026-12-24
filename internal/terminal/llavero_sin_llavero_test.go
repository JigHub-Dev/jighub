package terminal

import (
	"os"
	"path/filepath"
	"testing"
)

// Sin llavero en la carpeta personal no se llama a `security`: en macOS abriría una ventana en la pantalla.
func TestHayLlaveroMacSoloSiLaCarpetaPersonalTieneUno(t *testing.T) {
	casa := t.TempDir()
	t.Setenv("HOME", casa)
	t.Setenv("USERPROFILE", casa)
	if hayLlaveroMac() {
		t.Fatal("una carpeta personal vacía no tiene llavero")
	}
	dir := filepath.Join(casa, "Library", "Keychains")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login.keychain-db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !hayLlaveroMac() {
		t.Fatal("con login.keychain-db hay llavero")
	}
}
