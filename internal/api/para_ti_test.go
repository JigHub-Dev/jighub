package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIProyectosParaTi(t *testing.T) {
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
	if code, obj, _, _ := f.get("/api/v1/explore/for-you", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/explore/for-you", f.token(t, f.beto, f.beto, authz.ProjectRead)); code != http.StatusForbidden {
		t.Fatalf("sin user.community: %d %v", code, obj)
	}
	// beto es de acme: lo de su organización no es descubrir, así que el proyecto es de otra.
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	away, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "lejos", Name: "Lejos", JigdProject: "lejos", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE projects SET topics = ARRAY['agentes'], listed = true WHERE id = ANY($1)`, []uuid.UUID{f.pub.ID, away.ID})
	exec(`INSERT INTO topic_follows (user_id, topic) VALUES ($1, 'agentes')`, f.beto.ID)
	code, obj, rows, _ := f.get("/api/v1/explore/for-you", beto)
	if code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("el del tema seguido: %d %v", code, obj)
	}
	row := rows[0].(map[string]any)
	reasons, _ := row["reasons"].([]any)
	if row["project"] != "lejos" || len(reasons) != 1 || reasons[0] != "Del tema agentes, que sigues" {
		t.Fatalf("sugerencia: %v", row)
	}
	// Lo que pasa a privado deja de salir a quien no lo puede leer.
	exec(`UPDATE projects SET visibility = 'private' WHERE id = $1`, away.ID)
	if code, obj, rows, _ := f.get("/api/v1/explore/for-you", beto); code != http.StatusOK || len(rows) != 0 {
		t.Fatalf("privado: %d %v", code, obj)
	}
}
