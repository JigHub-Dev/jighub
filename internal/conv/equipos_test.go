package conv_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

func TestMencionDeEquipoSoloDesdeDentroYSoloAQuienLee(t *testing.T) {
	e := setup(t)
	bg := context.Background()
	ctx := conv.WithReadable(bg, readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	cata, _ := e.q.CreateUser(bg, store.CreateUserParams{Handle: "cata", DisplayName: "Cata"})
	fuera, _ := e.q.CreateUser(bg, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	for _, u := range []uuid.UUID{e.ana.ID, e.beto.ID, cata.ID} {
		if err := e.q.AddOrgMember(bg, store.AddOrgMemberParams{OrgID: e.proj.OrgID, UserID: u, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	team, err := e.q.CreateTeam(bg, store.CreateTeamParams{OrgID: e.proj.OrgID, Slug: "nucleo", Name: "Núcleo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{e.ana.ID, e.beto.ID, cata.ID} {
		if err := e.q.AddTeamMember(bg, store.AddTeamMemberParams{TeamID: team.ID, OrgID: e.proj.OrgID, UserID: u}); err != nil {
			t.Fatal(err)
		}
	}
	e.svc.CanUserRead = func(_ context.Context, userID, _ uuid.UUID) bool { return userID != cata.ID }
	count := func(id uuid.UUID) int {
		t.Helper()
		notes, err := e.q.ListNoticesForUser(bg, store.ListNoticesForUserParams{RecipientUserID: &id, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		return len(notes)
	}

	if _, err := e.svc.AddComment(ctx, sub, conv.User(fuera.ID, "fuera"), conv.CommentInput{Body: "@equipo/nucleo mirad"}); err != nil {
		t.Fatal(err)
	}
	if count(e.beto.ID) != 0 {
		t.Fatal("alguien de fuera de la organización no convoca a un equipo")
	}
	// Nombrado a la vez por su nombre y por el equipo: un solo aviso. Quien escribe no se avisa y quien no lee, tampoco.
	if _, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "@beto y @equipo/nucleo, ¿lo veis?"}); err != nil {
		t.Fatal(err)
	}
	if n := count(e.beto.ID); n != 1 {
		t.Fatalf("beto: %d avisos, quería 1", n)
	}
	if count(e.ana.ID) != 0 || count(cata.ID) != 0 {
		t.Fatalf("ni quien escribe ni quien no lee: ana %d, cata %d", count(e.ana.ID), count(cata.ID))
	}
}

// teamOf crea el equipo `nucleo` con ana (quien escribe en las pruebas) y n personas más, todas de la organización.
func teamOf(t *testing.T, e env, n int) []uuid.UUID {
	t.Helper()
	bg := context.Background()
	team, err := e.q.CreateTeam(bg, store.CreateTeamParams{OrgID: e.proj.OrgID, Slug: "nucleo", Name: "Núcleo"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{e.ana.ID}
	for i := range n {
		u, err := e.q.CreateUser(bg, store.CreateUserParams{Handle: fmt.Sprintf("p%03d", i), DisplayName: "P"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	for _, id := range ids {
		if err := e.q.AddOrgMember(bg, store.AddOrgMemberParams{OrgID: e.proj.OrgID, UserID: id, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddTeamMember(bg, store.AddTeamMemberParams{TeamID: team.ID, OrgID: e.proj.OrgID, UserID: id}); err != nil {
			t.Fatal(err)
		}
	}
	return ids[1:]
}

func notified(t *testing.T, e env, ids []uuid.UUID) (n int) {
	t.Helper()
	for _, id := range ids {
		notes, err := e.q.ListNoticesForUser(context.Background(), store.ListNoticesForUserParams{RecipientUserID: &id, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		n += len(notes)
	}
	return n
}

func TestMencionDeEquipoTopeDePersonasNiEditando(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	members := teamOf(t, e, 55)
	ana := conv.User(e.ana.ID, "ana")
	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "@equipo/nucleo mirad"})
	if err != nil {
		t.Fatal(err)
	}
	if n := notified(t, e, members); n != 50 {
		t.Fatalf("avisos: %d, quería 50", n)
	}
	for _, body := range []string{"nada", "@equipo/nucleo otra vez"} {
		if _, err := e.svc.EditComment(ctx, c.ID, ana, body); err != nil {
			t.Fatal(err)
		}
	}
	if n := notified(t, e, members); n != 50 {
		t.Fatalf("editar no avisa a más ni repite: %d, quería 50", n)
	}
}

func TestMencionDeEquipoFrenoPorHora(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	members := teamOf(t, e, 1)
	ana := conv.User(e.ana.ID, "ana")
	for i := range 12 {
		if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: fmt.Sprintf("@equipo/nucleo, vez %d", i)}); err != nil {
			t.Fatal(err) // pasar el freno no falla la escritura
		}
	}
	if n := notified(t, e, members); n != 10 {
		t.Fatalf("avisos: %d, quería 10", n)
	}
}

// Las personas de los subequipos cuentan dentro del mismo tope de cincuenta.
func TestMencionDeEquipoPadreTopeConSubequipos(t *testing.T) {
	e := setup(t)
	bg := context.Background()
	ctx := conv.WithReadable(bg, readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	members := teamOf(t, e, 55)
	hijo, err := e.q.GetTeamBySlug(bg, store.GetTeamBySlugParams{OrgID: e.proj.OrgID, Slug: "nucleo"})
	if err != nil {
		t.Fatal(err)
	}
	padre, err := e.q.CreateTeam(bg, store.CreateTeamParams{OrgID: e.proj.OrgID, Slug: "arriba", Name: "Arriba"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetTeamParent(bg, store.SetTeamParentParams{Parent: &padre.ID, ID: hijo.ID, OrgID: e.proj.OrgID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "@equipo/arriba mirad"}); err != nil {
		t.Fatal(err)
	}
	if n := notified(t, e, members); n != 50 {
		t.Fatalf("avisos a los del subequipo: %d, quería 50", n)
	}
}
