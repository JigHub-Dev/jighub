package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Retirar la descripción y los temas es solo de quien administra la instalación; mientras dura no se ponen otros, y deshacer
// los devuelve.
func TestRetirarTextosDeUnProyecto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	admin, zoe := e.account(t, "zoe", "", "")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: zoe.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	other, _ := e.account(t, "lia", "", "")
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	set := func(description, topic string) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, `UPDATE projects SET description = $2, topics = ARRAY[$3::text], homepage = 'https://ejemplo.test' WHERE id = $1`, p.ID, description, topic); err != nil {
			t.Fatal(err)
		}
	}
	texts := func() (got string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT concat_ws('|', description, array_to_string(topics, ','), homepage) FROM projects WHERE id = $1`, p.ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	set("de antes", "tema")
	before := texts()
	form := url.Values{"proyecto": {"equipo/jig"}, "motivo": {"abuso"}}
	other.cpost(t, "/moderacion/retirar-textos-proyecto", form)
	if got := texts(); got != before {
		t.Fatalf("otra cuenta retiró: %q", got)
	}
	if w := admin.cpost(t, "/moderacion/retirar-textos-proyecto", form); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar: %d %s", w.Code, body(w))
	}
	set("otra vez", "otro")
	if got := texts(); got != "||" {
		t.Errorf("retirados: %q", got)
	}
	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM moderation_actions WHERE text_project_id IS NOT NULL AND undone_at IS NULL`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if w := admin.cpost(t, "/moderacion/acciones/"+id.String()+"/deshacer", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("deshacer: %d %s", w.Code, body(w))
	}
	if got := texts(); got != before {
		t.Errorf("no volvieron: %q, antes %q", got, before)
	}
}
