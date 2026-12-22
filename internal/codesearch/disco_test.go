package codesearch_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
)

// Con el disco casi lleno no se escribe índice: tampoco al buscar desde una página.
func TestConElDiscoLlenoNoSeIndexa(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	f := newFixture(t, dbtest.Pool(t))
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	snap := f.snapshot(t, 2)
	pr, err := f.ix.Ensure(context.Background(), f.pid, "jig", snap)
	if !errors.Is(err, authz.ErrDiskFull) || pr.Done() {
		t.Fatalf("esperaba el freno del disco: %+v %v", pr, err)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM code_file WHERE project_id = $1", f.pid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("se guardaron %d filas con el disco lleno", n)
	}
}
