package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

func acct(u store.User, extra ...string) community.FeedAccount {
	return community.FeedAccount{UserID: u.ID, Handle: u.Handle, Name: u.DisplayName, Kind: u.Kind, Handles: append([]string{u.Handle}, extra...)}
}

func TestFeedGroupsWorkByTaskAndRespectsSources(t *testing.T) {
	e := newEnv(t)
	// ana (con su agente robot-ana) trabaja en la tarea «migrar» de herramientas; beto trabaja en «ajustes» y nadie lo sigue.
	e.land(t, e.proj, 1, "robot-ana", "ana", "migrar", 3*time.Hour)
	e.land(t, e.proj, 2, "robot-ana", "ana", "migrar", 2*time.Hour)
	e.land(t, e.proj, 3, "ana", "", "migrar", time.Hour)
	e.land(t, e.proj, 4, "beto", "", "ajustes", 30*time.Minute)
	e.revert(t, e.proj, 5, 2)
	ana := acct(e.ana, "robot-ana")
	in := community.FeedInput{Viewer: e.beto.ID, Visible: []uuid.UUID{e.proj.ID}, Accounts: []community.FeedAccount{ana}, Limit: 20}

	items, next, err := e.svc.Feed(e.ctx, in)
	if err != nil || !next.IsZero() {
		t.Fatalf("feed: %v next=%v", err, next)
	}
	if len(items) != 1 {
		t.Fatalf("sin observar nada solo sale lo de ana, agrupado por tarea: %+v", items)
	}
	w := items[0]
	if w.Kind != community.ItemWork || w.Task != "migrar" || w.Lands != 3 || w.Reverted != 1 || w.Kept != 2 || w.Via != community.FeedFollowed {
		t.Fatalf("tres lands de «migrar», uno revertido: %+v", w)
	}

	// Observar el proyecto suma lo de beto y marca «ambos» donde coinciden.
	in.Watched = []uuid.UUID{e.proj.ID}
	items, _, _ = e.svc.Feed(e.ctx, in)
	if len(items) != 2 {
		t.Fatalf("observar suma la tarea de beto: %+v", items)
	}
	by := map[string]community.FeedItem{}
	for _, it := range items {
		by[it.Task] = it
	}
	if by["migrar"].Via != "ambos" || by["ajustes"].Via != community.FeedWatched {
		t.Fatalf("vía de cada renglón: %+v", by)
	}
	// Las fuentes se separan.
	in.Source = community.FeedFollowed
	if items, _, _ = e.svc.Feed(e.ctx, in); len(items) != 1 || items[0].Task != "migrar" {
		t.Fatalf("solo seguidos: %+v", items)
	}
	in.Source = community.FeedWatched
	if items, _, _ = e.svc.Feed(e.ctx, in); len(items) != 2 {
		t.Fatalf("observados incluye los dos proyectos del proyecto observado: %+v", items)
	}
	// Quien no ve el proyecto no ve nada de él.
	in.Source, in.Visible = "", nil
	if items, _, _ = e.svc.Feed(e.ctx, in); len(items) != 0 {
		t.Fatalf("sin proyectos visibles no hay actividad: %+v", items)
	}
}

func TestFeedFiltersByAccountAndAuthorKind(t *testing.T) {
	e := newEnv(t)
	e.land(t, e.proj, 1, "robot-ana", "ana", "migrar", 3*time.Hour)
	e.land(t, e.proj, 2, "ana", "", "revisar", 2*time.Hour)
	e.land(t, e.proj, 3, "beto", "", "ajustes", time.Hour)
	ana, beto := acct(e.ana, "robot-ana"), acct(e.beto)
	in := community.FeedInput{Viewer: uuid.New(), Visible: []uuid.UUID{e.proj.ID}, Accounts: []community.FeedAccount{ana, beto}, Limit: 20}

	tasks := func(in community.FeedInput) map[string]bool {
		items, _, err := e.svc.Feed(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, it := range items {
			if it.Kind == community.ItemWork {
				out[it.Task] = true
			}
		}
		return out
	}
	if got := tasks(in); len(got) != 3 {
		t.Fatalf("sin filtros: %v", got)
	}
	in.Who = "ana"
	if got := tasks(in); len(got) != 2 || !got["migrar"] || !got["revisar"] {
		t.Fatalf("solo ana y su agente: %v", got)
	}
	in.Kind = community.AuthorAgent
	if got := tasks(in); len(got) != 1 || !got["migrar"] {
		t.Fatalf("solo lo que entró un agente de ana: %v", got)
	}
	in.Kind = community.AuthorPerson
	if got := tasks(in); len(got) != 1 || !got["revisar"] {
		t.Fatalf("solo lo que entró la propia ana: %v", got)
	}
	in.Who = "nadie"
	if got := tasks(in); len(got) != 0 {
		t.Fatalf("una cuenta que no sigues no filtra nada: %v", got)
	}
}

func TestFeedProjectsAndStarsNeverNameWatchedStarrers(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	np, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: other.ID, Slug: "nuevo", Name: "nuevo", JigdProject: "nuevo", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Star(e.ctx, e.ana, e.proj); err != nil { // ana (seguida) destaca herramientas
		t.Fatal(err)
	}
	if err := e.svc.Star(e.ctx, e.beto, e.proj); err != nil { // beto, que no se sigue, también
		t.Fatal(err)
	}
	viewer := uuid.New()
	in := community.FeedInput{
		Viewer: viewer, Visible: []uuid.UUID{e.proj.ID, np.ID}, Accounts: []community.FeedAccount{acct(e.ana, "robot-ana")},
		OrgIDs: []uuid.UUID{other.ID}, OrgProjects: []uuid.UUID{np.ID}, Watched: []uuid.UUID{e.proj.ID}, Limit: 20,
	}
	items, _, err := e.svc.Feed(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]community.FeedItem{}
	for _, it := range items {
		kinds[it.Kind] = it
	}
	if p := kinds[community.ItemProject]; p.ProjectID != np.ID {
		t.Fatalf("el proyecto nuevo de la organización seguida: %+v", items)
	}
	if s := kinds[community.ItemStarred]; s.Who != "ana" || s.ProjectID != e.proj.ID {
		t.Fatalf("la cuenta seguida destacó: %+v", items)
	}
	if s := kinds[community.ItemStars]; s.Stars != 2 || s.Who != "" {
		t.Fatalf("las estrellas del proyecto observado son solo una cuenta, sin nombres: %+v", items)
	}
	// Con un filtro de cuenta solo queda lo que hizo esa cuenta.
	in.Who = "ana"
	for _, it := range mustFeed(t, e, in) {
		if it.Kind == community.ItemProject || it.Kind == community.ItemStars {
			t.Fatalf("un filtro de cuenta no deja proyectos ni contadores: %+v", it)
		}
	}
	// La estrella de quien mira no cuenta para él.
	in.Who, in.Viewer = "", e.beto.ID
	if s := findKind(mustFeed(t, e, in), community.ItemStars); s.Stars != 1 {
		t.Fatalf("la propia estrella no suma: %+v", s)
	}
}

func TestFeedPaginatesWithACursor(t *testing.T) {
	e := newEnv(t)
	for i := int64(1); i <= 5; i++ {
		e.land(t, e.proj, i, "robot-ana", "ana", "tarea"+string(rune('a'+i)), time.Duration(6-i)*time.Hour)
	}
	in := community.FeedInput{Viewer: uuid.New(), Visible: []uuid.UUID{e.proj.ID}, Accounts: []community.FeedAccount{acct(e.ana, "robot-ana")}, Limit: 2}
	var seen []string
	for page := 0; page < 5; page++ {
		items, next, err := e.svc.Feed(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			seen = append(seen, it.Task)
		}
		if next.IsZero() {
			break
		}
		in.Before = next
	}
	if len(seen) != 5 {
		t.Fatalf("cinco tareas en tres páginas, sin repetir ni perder: %v", seen)
	}
	if seen[0] != "tareaf" || seen[4] != "tareab" {
		t.Fatalf("de la más nueva a la más vieja: %v", seen)
	}
}

func mustFeed(t *testing.T, e *env, in community.FeedInput) []community.FeedItem {
	t.Helper()
	items, _, err := e.svc.Feed(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func findKind(items []community.FeedItem, kind string) community.FeedItem {
	for _, it := range items {
		if it.Kind == kind {
			return it
		}
	}
	return community.FeedItem{}
}
