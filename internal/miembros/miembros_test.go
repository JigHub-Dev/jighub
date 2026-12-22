package miembros

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Cambiar o quitar un papel por fuera de este paquete dejaría sin aviso a las dueñas. BajaPertenencias solo se admite en la
// baja de la cuenta, que llama antes a Baja.
func TestNadieTocaLasPertenenciasPorFuera(t *testing.T) {
	directa := regexp.MustCompile(`\.(UpsertOrgMember|RemoveOrgMember|BajaPertenencias)\(`)
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "store" || d.Name() == "miembros" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range directa.FindAllStringSubmatch(string(raw), -1) {
			if m[1] == "BajaPertenencias" && strings.Contains(string(raw), "miembros.Baja(") {
				continue
			}
			t.Errorf("%s llama a %s: usa jighub/internal/miembros", path, m[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
