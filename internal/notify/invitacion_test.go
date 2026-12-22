package notify_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func invitacion(user uuid.UUID, key string) notify.Event {
	return notify.Event{Kind: notify.KindAccess, Targets: []uuid.UUID{user}, Key: key, Title: "Te invitaron a la organización @equipo",
		Href: "/orgs#invitaciones", Mail: notify.CatInvite}
}

// Sale sin tener encendidos los inmediatos, con su baja; otra al mismo destino el mismo día no sale.
func TestLaInvitacionSalePorCorreoUnaVezAlDia(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Digest: "nunca"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, nil, live.NewBus())
	var out []correo
	m := buzon(q, &out)
	if _, err := hub.Publish(ctx, invitacion(ana.ID, "acceso:invitacion:1")); err != nil {
		t.Fatal(err)
	}
	enviar(t, ctx, m, 1)
	want := "https://hub.test" + notify.UnsubscribePath + "?t=" + notify.UnsubscribeToken(claveBaja, ana.ID, notify.CatInvite)
	if out[0].unsubscribe != want || !strings.Contains(out[0].body, want) {
		t.Fatalf("baja %q:\n%s", out[0].unsubscribe, out[0].body)
	}
	if _, err := hub.Publish(ctx, invitacion(ana.ID, "acceso:invitacion:2")); err != nil {
		t.Fatal(err)
	}
	enviar(t, ctx, m, 0)
}

// Quien se dio de baja de todo no la recibe por correo.
func TestLaBajaTotalIncluyeLasInvitaciones(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := notify.Unsubscribe(ctx, q, ana.ID, notify.CatAll); err != nil {
		t.Fatal(err)
	}
	pr, err := q.GetPrefs(ctx, ana.ID)
	if err != nil || !slices.Contains(pr.EmailOffKinds, notify.CatInvite) {
		t.Fatalf("preferencias: %+v (%v)", pr, err)
	}
	if _, err := notify.New(q, nil, live.NewBus()).Publish(ctx, invitacion(ana.ID, "acceso:invitacion:1")); err != nil {
		t.Fatal(err)
	}
	var out []correo
	enviar(t, ctx, buzon(q, &out), 0)
}
