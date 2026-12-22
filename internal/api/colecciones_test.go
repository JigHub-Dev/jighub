package api_test

import (
	"net/http"
	"testing"
)

func TestAPIColecciones(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE projects SET listed = true`)
	exec(`INSERT INTO collections (slug, title) VALUES ('buenas', 'Buenas'), ('ocultas', 'Ocultas')`)
	exec(`INSERT INTO collection_items (collection_id, project_id, position)
		SELECT c.id, p.id, row_number() OVER (PARTITION BY c.id ORDER BY p.slug) FROM collections c, projects p
		WHERE (c.slug = 'buenas') OR (c.slug = 'ocultas' AND p.visibility = 'private')`)
	_, _, rows := f.send("GET", "/api/v1/collections", "", "")
	if len(rows) != 1 {
		t.Fatalf("solo la que enseña algo público: %v", rows)
	}
	code, obj, _ := f.send("GET", "/api/v1/collections/buenas", "", "")
	items, _ := obj["items"].([]any)
	if code != http.StatusOK || len(items) != 1 {
		t.Fatalf("solo el proyecto público: %d %v", code, obj)
	}
	for _, slug := range []string{"ocultas", "no-existe"} {
		if code, obj, _ := f.send("GET", "/api/v1/collections/"+slug, "", ""); code != http.StatusNotFound {
			t.Fatalf("%s: %d %v", slug, code, obj)
		}
	}
}
