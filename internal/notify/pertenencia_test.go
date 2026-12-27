package notify_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestTextoDeLosAvisosDePertenencia(t *testing.T) {
	d := map[string]any{"organización": "acme", "equipo": "nucleo"}
	if title, body, href := notify.MembershipText(context.Background(), audit.TeamJoined, "ana", d); title == "" || !strings.Contains(body, "@ana") || href != "/orgs/acme/equipos/nucleo" {
		t.Fatalf("entrada: %q %q %q", title, body, href)
	}
	if _, body, _ := notify.MembershipText(context.Background(), audit.OrgRemoved, "ana", d); strings.Contains(body, "@ana") {
		t.Fatalf("la salida no dice quién: %q", body)
	}
	if title, _, _ := notify.MembershipText(context.Background(), audit.TeamLeft, "ana", map[string]any{"organización": "acme"}); title != "" {
		t.Fatalf("sin equipo no hay aviso: %q", title)
	}
}

// El aviso es de la persona de la línea y de nadie más, una vez; lo que hizo ella misma no avisa.
func TestAvisoDePertenenciaSoloASuCuenta(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	ana, beto := users[0], users[1]
	for _, e := range []audit.Event{
		{ActorID: ana.ID, Action: audit.TeamJoined, ResourceKind: "user", ResourceID: beto.Handle, Detail: map[string]any{"organización": "acme", "equipo": "nucleo"}},
		{ActorID: ana.ID, Action: audit.TeamJoined, ResourceKind: "user", ResourceID: ana.Handle, Detail: map[string]any{"organización": "acme", "equipo": "nucleo"}},
		{ActorID: ana.ID, Action: audit.TeamJoined, ResourceKind: "user", ResourceID: beto.Handle, Detail: map[string]any{"organización": "acme", "equipo": "otro", "por_peticion": true}},
	} {
		if err := audit.Write(ctx, q, e); err != nil {
			t.Fatal(err)
		}
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	if n, err := hub.PublishMembership(ctx); err != nil || n != 1 {
		t.Fatalf("avisos: %d (%v)", n, err)
	}
	if n, err := hub.PublishMembership(ctx); err != nil || n != 0 {
		t.Fatalf("repetido: %d (%v)", n, err)
	}
	for _, c := range []struct {
		u    store.User
		want int
	}{{beto, 1}, {ana, 0}} {
		u, want := c.u, c.want
		rows, err := q.ListPendingMembershipNotices(ctx, store.ListPendingMembershipNoticesParams{Actions: []string{audit.TeamJoined}, MaxRows: 10})
		if err != nil || len(rows) != 0 {
			t.Fatalf("quedan por avisar: %d (%v)", len(rows), err)
		}
		got := 0
		for _, row := range inbox(t, ctx, q, u) {
			if row.Title == "Te sumaron a un equipo" {
				got++
			}
		}
		if got != want {
			t.Fatalf("@%s: %d avisos, se esperaban %d", u.Handle, got, want)
		}
	}
}
