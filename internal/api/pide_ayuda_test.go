package api_test

import (
	"context"
	"net/http"
	"testing"
)

// Solo sale lo que pide ayuda, y lo privado solo con «donde=todo» y quien lo lee.
func TestAPIPidenAyuda(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET listed = true WHERE id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	list := func(path, token string) []any {
		t.Helper()
		code, obj, _ := f.send("GET", path, token, "")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		rows, _ := obj["data"].([]any)
		return rows
	}
	if rows := list("/api/v1/starters/projects", ""); len(rows) != 0 {
		t.Fatalf("nadie ha pedido ayuda: %v", rows)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO project_help_wanted (project_id) SELECT id FROM projects WHERE org_id = $1`, f.org.ID); err != nil {
		t.Fatal(err)
	}
	if rows := list("/api/v1/starters/projects?donde=todo", ""); len(rows) != 1 || rows[0].(map[string]any)["project"] != "abierto" {
		t.Errorf("sin cuenta, solo lo público: %v", rows)
	}
}
