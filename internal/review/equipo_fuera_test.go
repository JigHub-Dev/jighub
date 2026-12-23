package review_test

import (
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Al pedirlo a una sola persona, quien puso que está fuera u ocupada va detrás de quien no.
func TestByLoadDejaAlFinalAQuienEstaFuera(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	var people []store.User
	for _, h := range []string{"ana", "bea", "carla"} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		people = append(people, u)
	}
	for i, availability := range []string{"fuera", "ocupada"} {
		if _, err := pool.Exec(ctx, `INSERT INTO profile_status (user_id, availability) VALUES ($1, $2)`, people[i].ID, availability); err != nil {
			t.Fatal(err)
		}
	}
	got, err := review.ByLoad(ctx, q, people)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Handle != "carla" || got[1].Handle != "bea" || got[2].Handle != "ana" {
		t.Fatalf("orden: %s, %s, %s", got[0].Handle, got[1].Handle, got[2].Handle)
	}
}
