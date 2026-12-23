package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Una imagen de la wiki se reporta, se oculta y se restaura; oculta no se sirve ni se lista, salvo a quien modera.
func TestOcultarUnaImagenDeLaWiki(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	other, lia := e.account(t, "lia", "", "")
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `INSERT INTO wiki_images (project_id, name, mime, data, uploaded_by, uploaded_by_name)
		VALUES ($1, 'fea', 'image/png', 'x', $2, 'lia') RETURNING id`, p.ID, lia.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	image := "/equipo/jig/wiki/-/imagen/" + id.String()
	listed := func() int {
		t.Helper()
		rows, err := e.q.ListWikiImages(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	other.cpost(t, image+"/ocultar", url.Values{})
	if listed() != 1 {
		t.Fatal("quien no mantiene el proyecto la ocultó")
	}
	if w := e.cpost(t, image+"/ocultar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("ocultar: %d %s", w.Code, body(w))
	}
	if n := listed(); n != 0 {
		t.Errorf("oculta y sigue en la lista: %d", n)
	}
	if _, err := e.q.GetWikiImage(ctx, store.GetWikiImageParams{ProjectID: p.ID, ID: id}); err == nil {
		t.Error("oculta y se sigue sirviendo")
	}
	if w := e.get(t, image); w.Code != http.StatusOK {
		t.Errorf("quien modera no la ve: %d", w.Code)
	}
	if w := e.cpost(t, image+"/mostrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("restaurar: %d %s", w.Code, body(w))
	}
	if n := listed(); n != 1 {
		t.Errorf("no volvió a la lista: %d", n)
	}
	var audited int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'moderation.wiki_image.%' AND resource_id = $1`, id.String()).Scan(&audited); err != nil {
		t.Fatal(err)
	}
	if audited != 2 {
		t.Errorf("auditoría: %d anotaciones", audited)
	}
}
