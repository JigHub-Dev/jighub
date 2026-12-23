package onboarding_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// El barrido borra de importaciones/ todo lo que no sea un envío en marcha (también lo que dejó una importación de una versión
// anterior), y no sale de la carpeta por un enlace.
func TestBarridoBorraLosClonesHuerfanos(t *testing.T) {
	e := newEnv(t)
	fuera := filepath.Join(t.TempDir(), "no-tocar")
	if err := os.WriteFile(fuera, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(e.svc.WorkDir, "importaciones")
	huerfano := filepath.Join(root, uuid.NewString())
	if err := os.MkdirAll(filepath.Join(huerfano, "repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	enlaces := []string{filepath.Join(root, uuid.NewString()), filepath.Join(huerfano, "repo.git", "sale"), filepath.Join(root, "suelto")}
	for _, l := range enlaces {
		if err := os.Symlink(filepath.Dir(fuera), l); err != nil {
			t.Fatal(err)
		}
	}
	e.svc.Sweep(e.ctx)
	if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
		t.Errorf("quedan carpetas que no son de un envío: %v %v", left, err)
	}
	if _, err := os.Stat(fuera); err != nil {
		t.Errorf("el barrido siguió un enlace y borró fuera: %v", err)
	}
}
