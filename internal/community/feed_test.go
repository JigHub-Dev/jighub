package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

func acct(u store.User, extra ...string) community.FeedAccount {
	return community.FeedAccount{Handles: append([]string{u.Handle}, extra...), UserIDs: []uuid.UUID{u.ID}}
}

func mustFeed(t *testing.T, e *env, in community.FeedInput) []community.FeedItem {
	t.Helper()
	items, err := e.svc.Feed(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestFeedGroupsFollowedWorkByTask(t *testing.T) {
	e := newEnv(t)
	// ana (con su agente robot-ana) trabaja en la tarea «migrar»; beto trabaja en «ajustes» y nadie lo sigue.
	e.land(t, e.proj, 1, "robot-ana", "ana", "migrar", 3*time.Hour)
	e.land(t, e.proj, 2, "robot-ana", "ana", "migrar", 2*time.Hour)
	e.land(t, e.proj, 3, "ana", "", "migrar", time.Hour)
	e.land(t, e.proj, 4, "beto", "", "ajustes", 30*time.Minute)
	e.revert(t, e.proj, 5, 2)
	in := community.FeedInput{Viewer: e.beto.ID, Visible: []uuid.UUID{e.proj.ID}, Accounts: []community.FeedAccount{acct(e.ana, "robot-ana")}, Limit: 20}

	items := mustFeed(t, e, in)
	if len(items) != 1 {
		t.Fatalf("solo sale lo de ana, agrupado por tarea: %+v", items)
	}
	if w := items[0]; w.Kind != community.ItemWork || w.Task != "migrar" || w.Lands != 3 || w.Reverted != 1 || w.Kept != 2 {
		t.Fatalf("tres lands de «migrar», uno revertido: %+v", w)
	}
	// Seguir la organización del proyecto trae todo lo suyo.
	in.OrgProjects = []uuid.UUID{e.proj.ID}
	if items := mustFeed(t, e, in); len(items) != 2 {
		t.Fatalf("la organización seguida suma la tarea de beto: %+v", items)
	}
	// Quien no ve el proyecto no ve nada de él.
	in.Visible = nil
	if items := mustFeed(t, e, in); len(items) != 0 {
		t.Fatalf("sin proyectos visibles no hay nada: %+v", items)
	}
}
