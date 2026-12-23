package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Una lista y una colección se reportan, y la administración retira su nombre y su descripción; mientras dura no se ponen
// otros, y deshacer los devuelve.
func TestRetirarTextosDeListasYColecciones(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	admin, zoe := e.account(t, "zoe", "", "")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: zoe.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	other, lia := e.account(t, "lia", "", "")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	one := func(query string, args ...any) (got string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, query, args...).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	var list, collection uuid.UUID
	if err := e.pl.QueryRow(ctx, `INSERT INTO project_lists (user_id, slug, name, description) VALUES ($1, 'mala', 'Mala', 'texto') RETURNING id`, lia.ID).Scan(&list); err != nil {
		t.Fatal(err)
	}
	if err := e.pl.QueryRow(ctx, `INSERT INTO collections (slug, title, description) VALUES ('fea', 'Fea', 'texto') RETURNING id`).Scan(&collection); err != nil {
		t.Fatal(err)
	}
	const listTexts = `SELECT concat_ws('|', name, description, slug) FROM project_lists WHERE id = $1`
	const collectionTexts = `SELECT concat_ws('|', title, description, slug) FROM collections WHERE id = $1`

	if w := admin.cpost(t, "/reportar", url.Values{"direccion": {"/u/lia/listas/mala"}, "motivo": {"abuso"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("reportar la lista: %d %s", w.Code, body(w))
	}
	if got := one(`SELECT target_kind FROM reports WHERE target_id = $1`, list.String()); got != "list" {
		t.Errorf("tipo del reporte: %q", got)
	}

	for _, x := range []struct {
		address, query, before, after string
		id                            uuid.UUID
		column                        string
	}{
		{"/u/lia/listas/mala", listTexts, "Mala|texto|mala", "Lista retirada||", list, "list_id"},
		{"/colecciones/fea", collectionTexts, "Fea|texto|fea", "Colección retirada||", collection, "collection_id"},
	} {
		form := url.Values{"direccion": {x.address}, "motivo": {"abuso"}}
		other.cpost(t, "/moderacion/retirar-lista", form)
		if got := one(x.query, x.id); got != x.before {
			t.Fatalf("%s: otra cuenta retiró: %q", x.address, got)
		}
		if w := admin.cpost(t, "/moderacion/retirar-lista", form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: retirar: %d %s", x.address, w.Code, body(w))
		}
		if x.column == "list_id" {
			exec(`UPDATE project_lists SET name = 'Otra', description = 'otra' WHERE id = $1`, x.id)
		} else {
			exec(`UPDATE collections SET title = 'Otra', description = 'otra' WHERE id = $1`, x.id)
		}
		if got := one(x.query, x.id); len(got) < len(x.after) || got[:len(x.after)] != x.after {
			t.Errorf("%s: retirados: %q", x.address, got)
		}
		action := one(`SELECT id::text FROM moderation_actions WHERE `+x.column+` = $1 AND undone_at IS NULL`, x.id)
		if w := admin.cpost(t, "/moderacion/acciones/"+action+"/deshacer", url.Values{}); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: deshacer: %d %s", x.address, w.Code, body(w))
		}
		if got := one(x.query, x.id); got != x.before {
			t.Errorf("%s: no volvieron: %q", x.address, got)
		}
	}
}
