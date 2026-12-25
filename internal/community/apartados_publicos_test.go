package community_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Lo apartado sigue diciendo «public» en su fila: en cuarentena, cerrado al restaurar o en duda no sale en ninguna lectura
// pública, ni su derivado, ni la cuenta apartada en las listas de personas.
func TestLoApartadoNoSaleAunqueSigaPublico(t *testing.T) {
	e := newEnv(t)
	mk := func(slug string) store.Project {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Topics: []string{"apartado"}, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sql := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	p := mk("retirable")
	fork := mk("derivado")
	sql(`UPDATE projects SET origin_project_id = $2 WHERE id = $1`, fork.ID, p.ID)
	col, err := e.svc.SaveCollection(e.ctx, community.Collection{Slug: "lista", Title: "Lista"}, []string{"acme/retirable"}, e.ana.ID)
	if err != nil {
		t.Fatal(err)
	}

	// seen cuenta en cuántas lecturas públicas asoman los dos proyectos del tema.
	check := func(t *testing.T, want int) {
		t.Helper()
		got := map[string]int{"buscar temas": 0, "temas": 0, "directorio de temas": 0}
		sm, err := e.svc.SitemapData(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		got["mapa del sitio"] = 0
		for _, x := range sm.Projects {
			if x.Slug == p.Slug || x.Slug == fork.Slug { // «herramientas», de newEnv, no cambia de estado
				got["mapa del sitio"]++
			}
		}
		found, err := e.svc.SearchTopics(e.ctx, "apartado", 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range found {
			got["buscar temas"] += x.N
		}
		top, err := e.svc.Topics(e.ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range top {
			got["temas"] += x.N
		}
		dir, err := e.svc.TopicDirectory(e.ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range dir {
			got["directorio de temas"] += x.Projects
		}
		feed, err := e.svc.NewInTopic(e.ctx, "apartado", 10)
		if err != nil {
			t.Fatal(err)
		}
		got["canal del tema"] = len(feed)
		for name, n := range got {
			if n != want {
				t.Errorf("%s: %d proyectos, quiero %d", name, n, want)
			}
		}
	}
	check(t, 2)

	for _, state := range []struct{ name, set, undo string }{
		{"cuarentena", "quarantined_at = now()", "quarantined_at = NULL"},
		{"cerrado al restaurar", "restore_closed_at = now()", "restore_closed_at = NULL"},
		{"en duda", "jigd_doubt_ms = 1", "jigd_doubt_ms = NULL"},
	} {
		t.Run(state.name, func(t *testing.T) {
			sql(`UPDATE projects SET `+state.set+` WHERE id = ANY($1)`, []uuid.UUID{p.ID, fork.ID})
			defer sql(`UPDATE projects SET `+state.undo+` WHERE id = ANY($1)`, []uuid.UUID{p.ID, fork.ID})
			check(t, 0)
			if ids, err := e.svc.CollectionProjects(e.ctx, col.ID); err != nil || len(ids) != 0 {
				t.Errorf("colección: %v %v", ids, err)
			}
			if c, err := e.svc.CollectionBySlug(e.ctx, col.Slug); err != nil || c.N != 0 {
				t.Errorf("recuento de la colección: %d %v", c.N, err)
			}
			if n, err := e.q.CountPublicForksOf(e.ctx, p.ID); err != nil || n != 0 {
				t.Errorf("derivados públicos: %d %v", n, err)
			}
		})
	}

	// Cerrado a todos, ni el derivado sale en la lista ni hay portada; en duda la portada la sigue viendo su dueño.
	sql(`UPDATE projects SET quarantined_at = now() WHERE id = $1`, fork.ID)
	if rows, err := e.svc.ForksAcross(e.ctx, p.ID, uuid.Nil); err != nil || len(rows) != 0 {
		t.Errorf("derivado en cuarentena en la lista: %d %v", len(rows), err)
	}
	if cards, err := e.svc.CardsOf(e.ctx, []uuid.UUID{fork.ID}); err != nil || len(cards) != 0 {
		t.Errorf("portada de un proyecto en cuarentena: %d %v", len(cards), err)
	}
	cards, err := e.svc.CardsOf(e.ctx, []uuid.UUID{p.ID})
	if err != nil || len(cards) != 1 || cards[0].Forks != 0 {
		t.Errorf("la portada del original no cuenta el derivado apartado: %+v %v", cards, err)
	}

	// Una cuenta en cuarentena no figura entre quienes destacan ni observan.
	if err := e.svc.Star(e.ctx, e.beto, p); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Watch(e.ctx, e.beto, p, community.WatchAll); err != nil {
		t.Fatal(err)
	}
	if people, err := e.svc.SearchPeople(e.ctx, "beto", 10, false); err != nil || len(people) != 1 {
		t.Fatalf("antes de apartarla se encuentra: %d %v", len(people), err)
	}
	sql(`UPDATE users SET quarantined_at = now() WHERE id = $1`, e.beto.ID)
	if people, err := e.svc.SearchPeople(e.ctx, "beto", 10, false); err != nil || len(people) != 0 {
		t.Errorf("la búsqueda de personas enseña una cuenta apartada: %d %v", len(people), err)
	}
	if rows, err := e.q.ListStargazers(e.ctx, store.ListStargazersParams{ProjectID: p.ID, Limit: 10}); err != nil || len(rows) != 0 {
		t.Errorf("destacaron: %d %v", len(rows), err)
	}
	if rows, err := e.q.ListWatchers(e.ctx, store.ListWatchersParams{ProjectID: p.ID, Limit: 10}); err != nil || len(rows) != 0 {
		t.Errorf("observan: %d %v", len(rows), err)
	}
}
