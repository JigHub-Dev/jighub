package notify_test

import (
	"context"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un cambio sensible llega una vez a cada dueño que no lo hizo, y a nadie de fuera.
func TestLosCambiosSensiblesLleganALosDuenos(t *testing.T) {
	ctx, q, org, _, users := setup(t)
	carmen, ana, bea := users[0], users[1], users[2]
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	other, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: other.ID, UserID: bea.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []audit.Event{
		{OrgID: &org.ID, ActorID: ana.ID, Action: audit.OrgStrongAuthOff, ResourceKind: "org", ResourceID: org.Slug},
		{OrgID: &org.ID, ActorID: ana.ID, Action: audit.MemberAdded, ResourceKind: "user", ResourceID: bea.Handle, Detail: map[string]any{"rol": "contributor"}},
	} {
		if err := audit.Write(ctx, q, e); err != nil {
			t.Fatal(err)
		}
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	for i, want := range []int{1, 0} {
		if n, err := hub.PublishSecurity(ctx); err != nil || n != want {
			t.Fatalf("pasada %d: %d avisos (%v), quería %d", i, n, err, want)
		}
	}
	for _, u := range []struct {
		who  store.User
		want int
	}{{carmen, 1}, {ana, 0}, {bea, 0}} {
		rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.who.ID, MaxFilas: 10})
		if err != nil || len(rows) != u.want {
			t.Errorf("@%s: %d avisos (%v), quería %d", u.who.Handle, len(rows), err, u.want)
		}
	}
}

func TestElAvisoDeQuienEsDueno(t *testing.T) {
	for _, c := range []struct {
		detail map[string]any
		want   string
	}{
		{map[string]any{"antes": "contributor", "después": "owner"}, "@ana hizo dueño a @beto"},
		{map[string]any{"antes": "owner", "después": "maintainer"}, "@ana quitó la propiedad a @beto"},
		{map[string]any{"antes": "contributor", "después": "contributor", "propuesto": "owner"}, "@ana propuso como dueño a @beto"},
		{map[string]any{"antes": "contributor", "después": "maintainer"}, ""},
	} {
		if _, what := notify.OrgChangeText(context.Background(), audit.MemberRole, "beto", "ana", c.detail); what != c.want {
			t.Errorf("%v: %q", c.detail, what)
		}
	}
}
