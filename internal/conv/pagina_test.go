package conv_test

import (
	"context"
	"errors"
	"math"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// La página trae el principio, el final y el tramo pedido; los contadores son los de la conversación entera y un comentario
// concreto sale aunque quede en medio.
func TestLecturaPaginada(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	v := conv.Viewer{UserID: &e.ana.ID}

	var ids []uuid.UUID
	for i := range 60 {
		c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "hilo " + strconv.Itoa(i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	var replies []uuid.UUID
	for i := range 20 {
		c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "respuesta " + strconv.Itoa(i), ThreadID: &ids[30]})
		if err != nil {
			t.Fatal(err)
		}
		replies = append(replies, c.ID)
	}

	shown := func(cv conv.Conversation) (threads map[uuid.UUID]*conv.Thread, mores []int64) {
		threads = map[uuid.UUID]*conv.Thread{}
		for _, en := range cv.Entries {
			switch {
			case en.Thread != nil:
				threads[en.Thread.Root.ID] = en.Thread
			case en.More != nil:
				mores = append(mores, en.More.After)
			}
		}
		return threads, mores
	}

	cv, err := e.svc.LoadPage(ctx, sub, v, conv.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got, mores := shown(cv)
	if len(got) != 30 || cv.Count != 80 || len(mores) != 1 || mores[0] != 10 || got[ids[30]] != nil {
		t.Fatalf("primera: %d hilos, %d comentarios, tramos %v", len(got), cv.Count, mores)
	}

	cv, err = e.svc.LoadPage(ctx, sub, v, conv.PageRequest{After: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got, mores = shown(cv); len(got) != 50 || got[ids[10]] == nil || len(mores) != 1 || mores[0] != 30 {
		t.Fatalf("segunda: %d hilos, tramos %v", len(got), mores)
	}

	cv, err = e.svc.LoadPage(ctx, sub, v, conv.PageRequest{Comment: &replies[10]})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = shown(cv)
	th := got[ids[30]]
	if th == nil {
		t.Fatal("no salió el hilo del comentario pedido")
	}
	found := false
	for _, r := range th.Replies {
		found = found || r.ID == replies[10]
	}
	if !found {
		t.Fatalf("no salió la respuesta pedida: %d, faltan %d", len(th.Replies), th.Omitted)
	}
}

// Una lista de la API no lee más de lo que cabe y sigue desde donde quedó.
func TestPlanDeHilos(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	for i := range 5 {
		if _, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "hilo " + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := e.svc.PlanThreads(ctx, sub, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	first, err := e.svc.ReadThreads(ctx, sub, conv.Viewer{}, p)
	if err != nil || len(first) != 3 || p.Next != first[2].Root.ID.String() {
		t.Fatalf("primera página: %d %q %v", len(first), p.Next, err)
	}
	after := first[2].Root.ID
	if p, err = e.svc.PlanThreads(ctx, sub, &after, 3); err != nil {
		t.Fatal(err)
	}
	rest, err := e.svc.ReadThreads(ctx, sub, conv.Viewer{}, p)
	if err != nil || len(rest) != 2 || p.Next != "" {
		t.Fatalf("segunda página: %d %q %v", len(rest), p.Next, err)
	}
	flat, err := e.svc.PlanComments(ctx, sub, &after, 10)
	if err != nil {
		t.Fatal(err)
	}
	if cs, err := e.svc.ReadComments(ctx, sub, conv.Viewer{}, flat); err != nil || len(cs) != 2 {
		t.Fatalf("sueltos: %d %v", len(cs), err)
	}
}

// Se pregunta si escribió sin leer los comentarios: el suyo, el de su agente y nada más.
func TestWroteInSinLeerlo(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	e.svc.RespondsFor = authz.New(e.q).RespondsFor
	e.svc.CanUserRead = readsAll2
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "ayudante", ResponsibleUserID: &e.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	wrote := func(u uuid.UUID, want bool) {
		t.Helper()
		if got, err := e.svc.WroteIn(ctx, sub, u); err != nil || got != want {
			t.Fatalf("WroteIn = %v %v, quería %v", got, err, want)
		}
	}
	wrote(e.ana.ID, false)
	if _, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "mío"}); err != nil {
		t.Fatal(err)
	}
	wrote(e.ana.ID, true)
	wrote(e.beto.ID, false)
	if _, err := e.svc.AddComment(ctx, sub, conv.Actor{Kind: "agent", UserID: &bot.ID, Name: bot.Handle}, conv.CommentInput{Body: "del agente"}); err != nil {
		t.Fatal(err)
	}
	wrote(e.beto.ID, true)
}

func readsAll2(context.Context, uuid.UUID, uuid.UUID) bool { return true }

// La isla del diff sigue los hilos por línea hacia atrás: cada uno sale una vez y se llega al más antiguo.
func TestHilosPorLineaPaginados(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	const total = 120
	want := map[uuid.UUID]bool{}
	for i := range total {
		c, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "línea " + strconv.Itoa(i),
			Anchor: &conv.Anchor{Tx: 3, Path: "a.go", Side: "new", Line: i + 1}})
		if err != nil {
			t.Fatal(err)
		}
		want[c.ID] = true
	}
	var before *uuid.UUID
	seen := map[uuid.UUID]bool{}
	pages := 0
	for {
		threads, next, _, err := e.svc.LinePage(ctx, sub, conv.Viewer{}, before)
		if err != nil {
			t.Fatal(err)
		}
		if pages++; pages > 3 {
			t.Fatalf("no acaba: %d páginas", pages)
		}
		for _, th := range threads {
			if seen[th.Root.ID] || !want[th.Root.ID] {
				t.Fatalf("página %d: hilo repetido o ajeno %s", pages, th.Root.ID)
			}
			seen[th.Root.ID] = true
		}
		if before = next; before == nil {
			break
		}
	}
	if len(seen) != total || pages != 3 {
		t.Fatalf("salieron %d de %d en %d páginas", len(seen), total, pages)
	}

	other := conv.Subject{Project: e.proj, Kind: "land", Key: "4"}
	var any uuid.UUID
	for id := range want {
		any = id
		break
	}
	if _, _, _, err := e.svc.LinePage(ctx, other, conv.Viewer{}, &any); !errors.Is(err, conv.ErrBadCursor) {
		t.Fatalf("cursor de otro cambio: %v", err)
	}
	if _, err := e.svc.LoadPage(ctx, sub, conv.Viewer{}, conv.PageRequest{After: math.MaxInt64, Thread: &any, Replies: math.MaxInt64}); err != nil {
		t.Fatalf("puesto enorme: %v", err)
	}
	if _, err := e.svc.PlanReplies(ctx, sub, any, math.MaxInt64, 20); err != nil {
		t.Fatalf("cursor enorme: %v", err)
	}
}
