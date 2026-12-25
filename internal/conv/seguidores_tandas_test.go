package conv_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Si el plazo del reparto vence a medias, la pasada siguiente sigue donde quedó: todos acaban con su aviso, uno cada uno.
func TestAvisosDeSeguidoresContinuan(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.svc.Register(conv.Kind{Name: "issue", Label: "issue", Subscribable: true, EveryComment: true,
		Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/issues/" + k }})
	sub := conv.Subject{Project: e.proj, Kind: "issue", Key: "1"}
	const followers = 250
	follows := map[uuid.UUID]bool{}
	for i := range followers {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: fmt.Sprintf("s%03d", i), DisplayName: "S"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.SetEveryComment(ctx, sub, u.ID); err != nil {
			t.Fatal(err)
		}
		follows[u.ID] = true
	}
	// Pasada la primera tanda, la base «tarda» hasta que vence el plazo.
	var mu sync.Mutex
	checked, slow := 0, true
	e.svc.CanUserRead = func(ctx context.Context, user, _ uuid.UUID) bool {
		mu.Lock()
		if follows[user] {
			checked++
		}
		wait := slow && checked > 200
		mu.Unlock()
		if wait {
			<-ctx.Done()
		}
		return true
	}
	defer conv.SetFollowTimeout(5 * time.Second)()
	if _, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "Ya está"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	slow = false
	mu.Unlock()
	count := func() (notices, people int) {
		if err := e.pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT recipient_user_id) FROM conv_notices WHERE kind = 'follow_discussion'`).Scan(&notices, &people); err != nil {
			t.Fatal(err)
		}
		return notices, people
	}
	if n, _ := count(); n == 0 || n >= followers {
		t.Fatalf("la primera pasada debía quedar a medias: %d avisos", n)
	}
	// Dos pasadas de mantenimiento: la primera termina y la segunda no tiene nada que hacer.
	for want := 1; want >= 0; want-- {
		if done, err := e.svc.ResumeFollowNotices(ctx); err != nil || done != want {
			t.Fatalf("pasada: %d terminados (se esperaban %d), %v", done, want, err)
		}
		if n, p := count(); n != followers || p != followers {
			t.Fatalf("faltan o sobran avisos: %d para %d personas, de %d", n, p, followers)
		}
	}
}
