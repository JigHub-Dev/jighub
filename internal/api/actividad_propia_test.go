package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func TestAPIActividadDeLoQueSigues(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserCommunity, authz.ProjectRead)
	if code, obj, _, _ := f.get("/api/v1/user/activity", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/user/activity", f.token(t, f.beto, f.beto, authz.ProjectRead)); code != http.StatusForbidden {
		t.Fatalf("sin user.read: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/user/activity?source=otra", beto); code != http.StatusBadRequest {
		t.Fatalf("source desconocido: %d %v", code, obj)
	}
	exec(`UPDATE projects SET topics = ARRAY['agentes'], listed = true WHERE id = $1`, f.pub.ID)
	exec(`INSERT INTO topic_follows (user_id, topic) VALUES ($1, 'agentes')`, f.beto.ID)
	code, obj, rows, _ := f.get("/api/v1/user/activity?source=followed", beto)
	if code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("un proyecto nuevo del tema: %d %v", code, obj)
	}
	row := rows[0].(map[string]any)
	if row["type"] != "new_project" || row["project"] != "acme/abierto" || row["topic"] != "agentes" || row["via"] != "followed" {
		t.Fatalf("renglón: %v", row)
	}
	// Lo que pasa a privado deja de salir en la siguiente petición.
	exec(`UPDATE projects SET visibility = 'private' WHERE id = $1`, f.pub.ID)
	if code, obj, rows, _ := f.get("/api/v1/user/activity", beto); code != http.StatusOK || len(rows) != 0 {
		t.Fatalf("privado: %d %v", code, obj)
	}
}
