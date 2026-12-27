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

// Cambiar una lista que ya existe entra entero o no cambia nada.
func TestUnCambioDeListaNoQuedaAMedias(t *testing.T) {
	m := withAccounts(t)
	m.withCommunity()
	ctx := context.Background()
	ana := jhSession(m.ana, authz.ProjectRead, authz.UserRead, authz.UserProfile)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := m.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, m.ana.ID, m.pub.ID)
	if code, body := sendAs(m.h, ana, "POST", "/api/v1/user/lists", `{"name":"Favoritos","add_projects":["acme/abierto"]}`); code != http.StatusCreated {
		t.Fatalf("crear lista: %d %s", code, body)
	}
	// Quitar entra; volver a poner falla: no puede quedar ni el nombre nuevo ni la lista vacía.
	exec(`CREATE FUNCTION cortar() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cortado'; END $$`)
	exec(`CREATE TRIGGER cortar BEFORE INSERT ON project_list_items FOR EACH ROW EXECUTE FUNCTION cortar()`)
	if code, body := sendAs(m.h, ana, "PATCH", "/api/v1/user/lists/favoritos",
		`{"name":"Otra","remove_projects":["acme/abierto"],"add_projects":["acme/abierto"]}`); code < http.StatusBadRequest {
		t.Fatalf("cambiar lista: %d %s", code, body)
	}
	var name string
	var items int
	err := m.pool.QueryRow(ctx, `SELECT name, (SELECT count(*) FROM project_list_items WHERE list_id = l.id) FROM project_lists l`).Scan(&name, &items)
	if err != nil || name != "Favoritos" || items != 1 {
		t.Fatalf("quedó %q con %d proyectos: %v", name, items, err)
	}
}
