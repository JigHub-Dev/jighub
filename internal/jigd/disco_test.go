package jigd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/authz"
)

func TestDiscoLlenoNoDejaEntrarContenidoEnJig(t *testing.T) {
	t.Cleanup(func() { authz.WatchDiskFile("") })
	flag := filepath.Join(t.TempDir(), "disco-lleno")
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	authz.WatchDiskFile(flag)
	ctx := context.Background()
	for _, op := range []string{"project_create", "project_copy", "blob_put"} {
		if admit(ctx, op, nil) == nil || admit(authz.AsSystem(ctx), op, nil) == nil {
			t.Errorf("%s debe quedar fuera con el disco lleno", op)
		}
	}
	for _, op := range []string{"project_delete", "projects", "ping"} {
		if err := admit(ctx, op, nil); err != nil {
			t.Errorf("%s libera o solo lee y no se frena: %v", op, err)
		}
	}
}
