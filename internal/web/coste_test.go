package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"jighub/internal/store"
)

// En un proyecto público, cuánto costó un issue y los más caros son de los miembros: quien no lo es no ve ni el panel.
func TestCosteSoloDeLosMiembros(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Cara"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	nora, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) VALUES ($1, $1, 1, 2, 'fixes')`, p.ID)
	e.sql(t, `INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, change_tx)
		VALUES ($1, $2, 'a', $3, 'm', 8765, 0, 0, 0, 2)`, p.ID, nora.ID, time.Now().UTC())

	const ficha, cifras = "/equipo/jig/issues/1", "/equipo/jig/estadisticas"
	expect(t, e.get(t, ficha), 200, "Cuánto costó", "8.765")
	expect(t, e.get(t, cifras), 200, "Issues más caros", "8.765")
	e.sessionFor(t, nora.ID)
	unseen(t, expect(t, e.get(t, ficha), 200), "Cuánto costó", "8.765")
	unseen(t, expect(t, e.get(t, cifras), 200), "Issues más caros", "8.765")
}
