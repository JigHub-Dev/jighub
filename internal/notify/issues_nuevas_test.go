package notify_test

import (
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestIssueNuevaSoloAQuienMantiene(t *testing.T) {
	u := ids(3) // 0 mantiene, 1 mantiene y está en silencio, 2 miembro en «todo»
	who := notify.Who{Members: u, Approvers: u[:2],
		Level: map[uuid.UUID]notify.Level{u[1]: notify.LevelSilent, u[2]: notify.LevelAll}}
	p := store.Project{ID: uuid.New()}
	got := func(urgent bool) []notify.Delivery {
		return notify.Plan(notify.Event{Project: p, Kind: notify.KindIssueOpened, Data: map[string]any{"urgent": urgent, "day": "2026-12-22"}}, who)
	}
	if d := got(false); len(d) != 1 || d[0].User != u[0] || d[0].Urgency != notify.Summary || d[0].Group == "" {
		t.Fatalf("una issue corriente va al resumen de quien mantiene: %+v", d)
	}
	if d := got(true); len(d) != 1 || d[0].User != u[0] || d[0].Urgency != notify.Immediate || d[0].Group != "" {
		t.Fatalf("la de seguridad va al momento, y el silencio se respeta: %+v", d)
	}
}

func TestIssuesNuevasEnUnaFilaAlDiaYSinQuienLaAbrio(t *testing.T) {
	ctx, q, _, p, users := setup(t) // carmen es dueño; ana y bea no
	hub := notify.New(q, nil, nil)
	open := func(n int, except ...uuid.UUID) {
		t.Helper()
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindIssueOpened, Title: "Issue #" + strconv.Itoa(n) + " abierto",
			Href: "/equipo/jig/issues/" + strconv.Itoa(n), Except: except, Data: map[string]any{"number": n, "day": "2026-12-22"},
			Key: "issue-abierto:" + strconv.Itoa(n)}); err != nil {
			t.Fatal(err)
		}
	}
	open(1, users[0].ID)
	if n, _ := q.CountOpenNotifications(ctx, users[0].ID); n != 0 {
		t.Fatalf("quien la abrió no recibe aviso, tiene %d", n)
	}
	open(2)
	open(3)
	open(3) // la misma no cuenta dos veces
	inbox, err := q.ListInbox(ctx, store.ListInboxParams{UserID: users[0].ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 1 || inbox[0].Title != "2 issues nuevas: #2, #3" || inbox[0].Href != "/equipo/jig/issues" {
		t.Fatalf("un resumen por proyecto y día: %+v", inbox)
	}
	for _, u := range users[1:] {
		if n, _ := q.CountOpenNotifications(ctx, u.ID); n != 0 {
			t.Fatalf("%s no mantiene el proyecto y recibió %d", u.Handle, n)
		}
	}
}
