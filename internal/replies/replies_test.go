package replies_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/replies"
	"jighub/internal/store"
)

func TestClean(t *testing.T) {
	title, body, err := replies.Clean("  Pedir   más datos ", "\r\nHola,\r\n  ¿puedes mandar el registro?\n\n")
	if err != nil || title != "Pedir más datos" || body != "Hola,\n  ¿puedes mandar el registro?" {
		t.Fatalf("limpiar: %q %q %v", title, body, err)
	}
	for _, c := range []struct{ title, body string }{{"", "x"}, {"   ", "x"}, {strings.Repeat("a", 61), "x"}} {
		if _, _, err := replies.Clean(c.title, c.body); !errors.Is(err, replies.ErrTitle) {
			t.Errorf("título %q: %v", c.title, err)
		}
	}
	for _, body := range []string{"", " \n ", strings.Repeat("ñ", 4001)} {
		if _, _, err := replies.Clean("t", body); !errors.Is(err, replies.ErrBody) {
			t.Errorf("texto de %d caracteres: %v", len([]rune(body)), err)
		}
	}
	// Los límites se cuentan en caracteres, no en bytes.
	if _, _, err := replies.Clean(strings.Repeat("ñ", 60), strings.Repeat("ñ", 4000)); err != nil {
		t.Errorf("justo en el límite: %v", err)
	}
}

func TestSavedRepliesCRUD(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	svc := replies.New(q, pool)
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	beto, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})

	if list, err := svc.List(ctx, ana.ID); err != nil || len(list) != 0 {
		t.Fatalf("al principio no hay ninguna: %v %v", list, err)
	}
	r, err := svc.Create(ctx, ana.ID, "Pedir más datos", "¿Qué versión usas?")
	if err != nil || r.Title != "Pedir más datos" || r.Body != "¿Qué versión usas?" {
		t.Fatalf("crear: %+v %v", r, err)
	}
	// El título no se repite, ni cambiando mayúsculas; otra persona sí puede usarlo.
	if _, err := svc.Create(ctx, ana.ID, "PEDIR más datos", "otro"); !errors.Is(err, replies.ErrTaken) {
		t.Fatalf("título repetido: %v", err)
	}
	if _, err := svc.Create(ctx, beto.ID, "Pedir más datos", "lo de Beto"); err != nil {
		t.Fatalf("otra persona, mismo título: %v", err)
	}
	if _, err := svc.Create(ctx, ana.ID, "", "x"); !errors.Is(err, replies.ErrTitle) {
		t.Fatalf("sin título: %v", err)
	}

	// Cambiar y leer; lo de otra persona no existe.
	up, err := svc.Update(ctx, ana.ID, r.ID, "Pedir versión", "¿Qué versión de jig usas?")
	if err != nil || up.Title != "Pedir versión" {
		t.Fatalf("cambiar: %+v %v", up, err)
	}
	if _, err := svc.Update(ctx, beto.ID, r.ID, "robada", "x"); !errors.Is(err, replies.ErrNotFound) {
		t.Fatalf("cambiar la de otra persona: %v", err)
	}
	if _, err := svc.Get(ctx, beto.ID, r.ID); !errors.Is(err, replies.ErrNotFound) {
		t.Fatalf("leer la de otra persona: %v", err)
	}
	if err := svc.Delete(ctx, beto.ID, r.ID); !errors.Is(err, replies.ErrNotFound) {
		t.Fatalf("borrar la de otra persona: %v", err)
	}
	got, err := svc.Get(ctx, ana.ID, r.ID)
	if err != nil || got.Body != "¿Qué versión de jig usas?" {
		t.Fatalf("leer: %+v %v", got, err)
	}
	if err := svc.Delete(ctx, ana.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, ana.ID, r.ID); !errors.Is(err, replies.ErrNotFound) {
		t.Fatalf("borrar dos veces: %v", err)
	}
}

func TestSavedRepliesLimit(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	svc := replies.New(q, pool)
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	beto, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})

	var last replies.Reply
	for i := 1; i <= replies.MaxPerUser; i++ {
		var err error
		if last, err = svc.Create(ctx, ana.ID, "Respuesta "+strconv.Itoa(i), "texto "+strconv.Itoa(i)); err != nil {
			t.Fatalf("la %d cabe: %v", i, err)
		}
	}
	if _, err := svc.Create(ctx, ana.ID, "Una más", "x"); !errors.Is(err, replies.ErrLimit) {
		t.Fatalf("la 51 no cabe: %v", err)
	}
	// El tope es por persona.
	if _, err := svc.Create(ctx, beto.ID, "Una más", "x"); err != nil {
		t.Fatalf("Beto empieza de cero: %v", err)
	}
	// Borrar una libera un lugar.
	if err := svc.Delete(ctx, ana.ID, last.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, ana.ID, "Una más", "x"); err != nil {
		t.Fatalf("tras borrar cabe otra: %v", err)
	}
	list, err := svc.List(ctx, ana.ID)
	if err != nil || len(list) != replies.MaxPerUser {
		t.Fatalf("lista: %d %v", len(list), err)
	}
}
