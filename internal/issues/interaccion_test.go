package issues_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func (e env) newUser(t *testing.T, handle string) store.User {
	t.Helper()
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// noticeKinds son los tipos de aviso que tiene una persona sobre el issue #n.
func noticeKinds(t *testing.T, e env, u store.User, n int) []string {
	t.Helper()
	notes, err := e.q.ListNoticesForUser(context.Background(), store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range notes {
		if x.SubjectKind == "issue" && x.SubjectKey == strconv.Itoa(n) {
			out = append(out, x.Kind)
		}
	}
	return out
}

func hasKind(kinds []string, k string) bool {
	for _, x := range kinds {
		if x == k {
			return true
		}
	}
	return false
}

func TestSubscriptionsAreAutomaticAndMuteWins(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	beto := e.newUser(t, "beto")
	carla := e.newUser(t, "carla")
	b := conv.User(beto.ID, "beto")

	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Falla el login"})
	if err != nil {
		t.Fatal(err)
	}
	sub := func(u store.User) string {
		s, err := e.svc.SubscriptionOf(ctx, e.cp, i.Number, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return s.State
	}
	if sub(e.ana) != conv.SubSubscribed {
		t.Fatalf("quien abre queda suscrito: %q", sub(e.ana))
	}
	if sub(beto) != "" {
		t.Fatalf("beto no sigue nada todavía: %q", sub(beto))
	}
	// Comentar suscribe.
	if _, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), b, conv.CommentInput{Body: "Yo también lo veo"}); err != nil {
		t.Fatal(err)
	}
	if sub(beto) != conv.SubSubscribed {
		t.Fatalf("quien comenta queda suscrito: %q", sub(beto))
	}
	// Ser mencionado suscribe (carla).
	if _, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), ana, conv.CommentInput{Body: "Lo mira @carla"}); err != nil {
		t.Fatal(err)
	}
	if sub(carla) != conv.SubSubscribed {
		t.Fatalf("quien es mencionado queda suscrito: %q", sub(carla))
	}
	// Ser asignado suscribe (robot tiene cuenta de agente).
	if err := e.svc.Assign(ctx, e.cp, i.Number, ana, "robot"); err != nil {
		t.Fatal(err)
	}
	if sub(e.bot) != conv.SubSubscribed {
		t.Fatalf("quien es asignado queda suscrito: %q", sub(e.bot))
	}

	// Beto silencia: cerrar el issue no le avisa, a carla sí.
	if err := e.svc.Mute(ctx, e.cp, i.Number, beto.ID); err != nil {
		t.Fatal(err)
	}
	// Un comentario suyo no deshace el silencio.
	if _, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), b, conv.CommentInput{Body: "Otro dato"}); err != nil {
		t.Fatal(err)
	}
	if sub(beto) != conv.SubMuted {
		t.Fatalf("comentar no deshace el silencio: %q", sub(beto))
	}
	if err := e.svc.Close(ctx, e.cp, i.Number, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if hasKind(noticeKinds(t, e, beto, i.Number), "closed") {
		t.Fatalf("beto silenció: no debe recibir el cierre: %v", noticeKinds(t, e, beto, i.Number))
	}
	if !hasKind(noticeKinds(t, e, carla, i.Number), "closed") {
		t.Fatalf("carla sigue el issue: debe recibir el cierre: %v", noticeKinds(t, e, carla, i.Number))
	}
	if err := e.svc.Reopen(ctx, e.cp, i.Number, ana); err != nil {
		t.Fatal(err)
	}
	if hasKind(noticeKinds(t, e, beto, i.Number), "reopened") || !hasKind(noticeKinds(t, e, carla, i.Number), "reopened") {
		t.Fatalf("la reapertura sigue la misma regla: beto=%v carla=%v", noticeKinds(t, e, beto, i.Number), noticeKinds(t, e, carla, i.Number))
	}

	// Lo que se le dirige a él sí llega aunque haya silenciado: una mención directa y ser asignado.
	if _, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), ana, conv.CommentInput{Body: "@beto mira esto"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Assign(ctx, e.cp, i.Number, ana, "beto"); err != nil {
		t.Fatal(err)
	}
	kinds := noticeKinds(t, e, beto, i.Number)
	if !hasKind(kinds, "mention") || !hasKind(kinds, "assigned") {
		t.Fatalf("mención y asignación llegan aunque esté silenciado: %v", kinds)
	}
	if sub(beto) != conv.SubMuted {
		t.Fatalf("ni la mención ni la asignación deshacen el silencio: %q", sub(beto))
	}
	// Una respuesta a su comentario tampoco le llega mientras silencia.
	root, err := e.conv.Load(ctx, issues.Subject(e.cp, i.Number), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var rootID uuid.UUID
	for _, en := range root.Entries {
		if en.Thread != nil && en.Thread.Root.Author.Name == "beto" {
			rootID = en.Thread.Root.ID
		}
	}
	if rootID == uuid.Nil {
		t.Fatal("no encuentro el comentario de beto")
	}
	if _, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), ana, conv.CommentInput{Body: "Gracias", ThreadID: &rootID}); err != nil {
		t.Fatal(err)
	}
	if hasKind(noticeKinds(t, e, beto, i.Number), "reply") {
		t.Fatalf("una respuesta no llega a quien silenció: %v", noticeKinds(t, e, beto, i.Number))
	}

	// Suscribirse a mano vuelve a recibir; quitar la fila deja sin nada.
	if err := e.svc.Subscribe(ctx, e.cp, i.Number, beto.ID); err != nil {
		t.Fatal(err)
	}
	if sub(beto) != conv.SubSubscribed {
		t.Fatalf("suscribirse a mano: %q", sub(beto))
	}
	if had, err := e.svc.Unsubscribe(ctx, e.cp, i.Number, beto.ID); err != nil || !had {
		t.Fatalf("quitar: %v %v", had, err)
	}
	if had, _ := e.svc.Unsubscribe(ctx, e.cp, i.Number, beto.ID); had || sub(beto) != "" {
		t.Fatalf("quitar es idempotente: %v %q", had, sub(beto))
	}
	if err := e.svc.Mute(ctx, e.cp, 99, beto.ID); !errors.Is(err, issues.ErrNotFound) {
		t.Fatalf("silenciar uno que no existe: %v", err)
	}
	if err := e.conv.SetSubscription(ctx, issues.Subject(e.cp, i.Number), beto.ID, "otro"); !errors.Is(err, conv.ErrBadSubscription) {
		t.Fatalf("estado desconocido: %v", err)
	}
}

func TestPinnedIssues(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"Uno", "Dos", "Tres", "Cuatro", "Cinco"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{1, 2, 3} {
		if err := e.svc.Pin(ctx, e.cp, n, ana); err != nil {
			t.Fatalf("fijar #%d: %v", n, err)
		}
	}
	// Fijar uno ya fijado no hace nada (ni evento ni error); el cuarto no cabe.
	if err := e.svc.Pin(ctx, e.cp, 2, ana); err != nil {
		t.Fatalf("fijar otra vez: %v", err)
	}
	if err := e.svc.Pin(ctx, e.cp, 4, ana); !errors.Is(err, issues.ErrPinLimit) {
		t.Fatalf("el cuarto fijado: %v", err)
	}
	if err := e.svc.Pin(ctx, e.cp, 99, ana); !errors.Is(err, issues.ErrNotFound) {
		t.Fatalf("fijar uno que no existe: %v", err)
	}
	if got := eventKinds(t, e, 2); len(got) != 1 || got[0] != "pinned" {
		t.Fatalf("eventos del #2 = %v", got)
	}

	// La lista sin filtros los pone arriba, el más recién fijado primero; con una búsqueda manda su orden.
	res, err := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open"))
	if err != nil {
		t.Fatal(err)
	}
	var order []int
	for _, i := range res.Items {
		order = append(order, i.Number)
	}
	want := []int{3, 2, 1, 5, 4}
	for k := range want {
		if order[k] != want[k] {
			t.Fatalf("orden con fijados = %v, quiero %v", order, want)
		}
	}
	if !res.Items[0].Pinned() || res.Items[3].Pinned() {
		t.Fatalf("Pinned() de la lista: %+v", res.Items)
	}
	res, _ = e.svc.List(ctx, e.cp, issues.ParseQuery("is:open orden:antiguos"))
	if res.Items[0].Number != 1 || res.Items[1].Number != 2 || res.Items[2].Number != 3 || res.Items[3].Number != 4 {
		t.Fatalf("con orden explícito no se reordena: %+v", res.Items)
	}
	only, _ := e.svc.List(ctx, e.cp, issues.ParseQuery("is:fijado"))
	if only.Total != 3 {
		t.Fatalf("is:fijado = %d", only.Total)
	}
	if q := issues.ParseQuery("is:open is:fijado").String(); q != "is:open is:fijado" {
		t.Fatalf("la búsqueda canónica pierde el fijado: %q", q)
	}
	if pinned, err := e.svc.Pinned(ctx, e.cp); err != nil || len(pinned) != 3 {
		t.Fatalf("Pinned = %d %v", len(pinned), err)
	}

	// Desfijar libera un hueco y deja su evento; cerrar un fijado lo desfija sin ocupar hueco.
	if err := e.svc.Unpin(ctx, e.cp, 1, ana); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Unpin(ctx, e.cp, 1, ana); err != nil {
		t.Fatalf("desfijar otra vez: %v", err)
	}
	if got := eventKinds(t, e, 1); got[len(got)-1] != "unpinned" || len(got) != 2 {
		t.Fatalf("eventos del #1 = %v", got)
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Get(ctx, e.cp, 2); got.Pinned() {
		t.Fatal("un issue cerrado deja de estar fijado")
	}
	if err := e.svc.Pin(ctx, e.cp, 2, ana); !errors.Is(err, issues.ErrState) {
		t.Fatalf("un cerrado no se fija: %v", err)
	}
	for _, n := range []int{4, 5} {
		if err := e.svc.Pin(ctx, e.cp, n, ana); err != nil {
			t.Fatalf("fijar #%d tras liberar huecos: %v", n, err)
		}
	}
}

// El bloqueo de un issue frena las reacciones nuevas a la descripción, no quitar la propia.
func TestReaccionesEnUnIssueBloqueado(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	beto := e.newUser(t, "beto")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Falla el login", Body: "Detalle"})
	if err != nil {
		t.Fatal(err)
	}
	desc, err := e.conv.EnsureDescriptionID(ctx, issues.Subject(e.cp, i.Number))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.conv.ToggleReaction(ctx, desc, beto.ID, "+1"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Lock(ctx, e.cp, i.Number, ana, issues.LockReasons[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conv.ToggleReaction(ctx, desc, beto.ID, "cohete"); !errors.Is(err, conv.ErrLocked) {
		t.Fatalf("poner en un issue bloqueado: %v", err)
	}
	if on, err := e.conv.ToggleReaction(ctx, desc, beto.ID, "+1"); err != nil || on {
		t.Fatalf("quitar la propia: %v %v", on, err)
	}
	if _, err := e.conv.ToggleReaction(conv.WithModerator(ctx), desc, e.ana.ID, "+1"); err != nil {
		t.Fatalf("triaje o moderación: %v", err)
	}
}
