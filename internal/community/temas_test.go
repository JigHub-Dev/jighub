package community_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
)

func TestTemasSeguidosEnActividad(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET topics = '{agentes}', visibility = 'public', listed = true WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	feed := func() []community.FeedItem {
		t.Helper()
		items, _, err := e.svc.Feed(e.ctx, community.FeedInput{Viewer: e.beto.ID, Visible: []uuid.UUID{e.proj.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	if got := feed(); len(got) != 0 {
		t.Fatalf("sin seguir el tema no sale: %+v", got)
	}
	if err := e.svc.FollowTopic(e.ctx, e.beto.ID, "agentes"); err != nil {
		t.Fatal(err)
	}
	if got := feed(); len(got) != 1 || got[0].Kind != community.ItemProject || got[0].Topic != "agentes" {
		t.Fatalf("el proyecto nuevo del tema: %+v", got)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET visibility = 'private' WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if got := feed(); len(got) != 0 {
		t.Fatalf("lo privado no sale por un tema: %+v", got)
	}
	for _, malo := range []string{"<script>", "no existe", "ñandú", "x", "go,rust"} {
		if err := e.svc.FollowTopic(e.ctx, e.beto.ID, malo); !errors.Is(err, community.ErrBadTopic) {
			t.Fatalf("seguir %q: %v", malo, err)
		}
	}
	// En mayúsculas es el mismo tema: ni gasta otro sitio ni queda sin poderse dejar.
	if err := e.svc.FollowTopic(e.ctx, e.beto.ID, "Agentes"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.FollowedTopics(e.ctx, e.beto.ID); err != nil || len(got) != 1 || got[0] != "agentes" {
		t.Fatalf("los temas seguidos: %v %v", got, err)
	}
	for i := 1; i < community.TopicFollowsMax; i++ {
		if err := e.svc.FollowTopic(e.ctx, e.beto.ID, fmt.Sprintf("t%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.FollowTopic(e.ctx, e.beto.ID, "uno-mas"); !errors.Is(err, community.ErrTooManyTopics) {
		t.Fatalf("el tope: %v", err)
	}
	if err := e.svc.FollowTopic(e.ctx, e.beto.ID, "agentes"); err != nil {
		t.Fatalf("repetir uno que ya sigue no cuenta contra el tope: %v", err)
	}
}
