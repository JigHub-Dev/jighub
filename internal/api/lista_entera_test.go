package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
)

// Si los proyectos de una lista nueva no entran, la lista no se queda: repetir la petición no crea otra.
func TestUnaListaNuevaNoQuedaAMedias(t *testing.T) {
	m := withAccounts(t)
	m.withCommunity()
	ctx := context.Background()
	ana := jhSession(m.ana, authz.ProjectRead, authz.UserRead, authz.UserProfile)
	for _, q := range []string{
		`CREATE FUNCTION cortar() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cortado'; END $$`,
		`CREATE TRIGGER cortar BEFORE INSERT ON project_list_items FOR EACH ROW EXECUTE FUNCTION cortar()`,
	} {
		if _, err := m.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.pool.Exec(ctx, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, m.ana.ID, m.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, body := sendAs(m.h, ana, "POST", "/api/v1/user/lists", `{"name":"Favoritos","add_projects":["acme/abierto"]}`); code < http.StatusBadRequest {
		t.Fatalf("crear lista: %d %s", code, body)
	}
	var n int
	if err := m.pool.QueryRow(ctx, `SELECT count(*) FROM project_lists`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("quedaron %d listas: %v", n, err)
	}
}
