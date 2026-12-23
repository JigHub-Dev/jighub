package webhooks_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func TestTareasEnRunnersSoloAQuienLasMarcaYUnaVez(t *testing.T) {
	for _, typ := range []string{webhooks.TaskFinished, webhooks.TaskHeld} {
		if !webhooks.KnownType(typ) || !webhooks.Explicit(typ) || webhooks.Matches([]string{webhooks.Wildcard}, typ) {
			t.Fatalf("%s: tipo conocido que solo llega marcándolo", typ)
		}
	}
	e := setup(t)
	marked := newRecv(200)
	defer marked.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "tareas", URL: marked.srv.URL,
		Events: []string{webhooks.TaskFinished, webhooks.TaskHeld}}); err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	run := store.TaskRun{ID: uuid.New(), Task: "probar", Tx: 9, State: "failed", ActorName: "ana"}
	b.TaskRunFinished(e.ctx, e.p, run)
	b.TaskRunFinished(e.ctx, e.p, run)
	b.TaskWaiting(e.ctx, e.p, "publicar", 4, "una")
	b.TaskWaiting(e.ctx, e.p, "publicar", 4, "una")
	if marked.count() != 2 {
		t.Fatalf("entregas: %d", marked.count())
	}
	if got := compacto(marked.hits[0].body); !strings.Contains(got, `"state":"failed"`) || !strings.Contains(got, `"task":"probar"`) {
		t.Errorf("acabada: %s", got)
	}
	// El flujo de eventos las da solo a los miembros.
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 0 {
		t.Fatalf("un visitante recoge %d, %v", len(rows), err)
	}
}
