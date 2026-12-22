package releases_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

// El barrido quita los archivos a medias, no los terminados de un proyecto o una etiqueta con «.part» en el nombre.
func TestSweepKeepsFinishedFilesNamedPart(t *testing.T) {
	ctx, p, _, _, svc := clashEnv(t, fakeJig{}, &markJig{})
	dir := filepath.Join(svc.Dir(), "releases", p.ID.String(), uuid.NewString())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{ // nombre -> se queda
		"lib.partition-v1.tar.gz":       true,
		"app-v1.part.zip":               true,
		uuid.NewString() + ".part":      false,
		"app-v1.tar.gz.part-3141592653": false,
	}
	old := time.Now().Add(-48 * time.Hour)
	for name := range files {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(f, old, old); err != nil {
			t.Fatal(err)
		}
	}
	svc.SweepFiles(ctx)
	for name, keep := range files {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != keep {
			t.Errorf("%s: se queda %v, quería %v", name, err == nil, keep)
		}
	}
}
