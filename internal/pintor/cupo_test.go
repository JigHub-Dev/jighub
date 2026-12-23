package pintor

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

func init() {
	Register("prueba.lento", func(src []byte, at string) (string, error) {
		time.Sleep(300 * time.Millisecond)
		return string(src) + at, nil
	})
}

// Un visitante que insiste con el mismo texto en muchos @N gasta su rato de pintor y no quita el pintado a otro; lo que se le
// niega no se recuerda.
func TestCupoDeVisitante(t *testing.T) {
	p := start(2, cpuLimit, os.Args[0])
	p.wall = time.Minute
	var ahead atomic.Int64
	p.now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	p.anons = tope.NewAllowance(500*time.Millisecond, anonWindow, p.now) // dos pintadas
	Install(p)
	defer func() { Install(nil); p.Close() }()
	visit := func(ip string) context.Context {
		return authz.WithActor(tope.WithOrigin(context.Background(), ip), authz.Anonymous)
	}
	greedy, other := visit("192.0.2.1"), visit("192.0.2.2")
	account := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	paint := func(ctx context.Context, at int) error {
		out, err := Do(ctx, "prueba.lento", []byte("readme@"), strconv.Itoa(at), func() (string, error) { return "local", nil })
		if err == nil && out != "readme@"+strconv.Itoa(at) {
			t.Errorf("@%d: %q", at, out)
		}
		return err
	}

	var done atomic.Int64
	var wg sync.WaitGroup
	for at := 1; at <= 8; at++ {
		wg.Go(func() {
			switch err := paint(greedy, at); {
			case err == nil:
				done.Add(1)
			case !errors.Is(err, ErrBusy):
				t.Errorf("@%d: %v", at, err)
			}
		})
	}
	if err := paint(other, 100); err != nil {
		t.Fatalf("otro visitante, mientras uno insiste: %v", err)
	}
	wg.Wait()
	if n := done.Load(); n < 1 || n > 2 { // una pasa el cupo a la segunda
		t.Fatalf("pintadas del que insiste: %d", n)
	}
	if !Spent(greedy) || Spent(other) || Spent(account) {
		t.Fatalf("gastado: %v %v %v", Spent(greedy), Spent(other), Spent(account))
	}
	if err := paint(greedy, 20); !errors.Is(err, ErrBusy) {
		t.Fatalf("gastado lo suyo: %v", err)
	}
	if err := paint(other, 20); err != nil {
		t.Fatalf("lo que se le negó a uno, para otro: %v", err)
	}
	if err := paint(greedy, 20); err != nil {
		t.Fatalf("lo ya pintado no cuenta: %v", err)
	}
	for at := 30; at < 33; at++ {
		if err := paint(account, at); err != nil {
			t.Fatalf("con cuenta: %v", err)
		}
	}
	ahead.Store(int64(anonWindow))
	if err := paint(greedy, 40); err != nil {
		t.Fatalf("pasada la ventana: %v", err)
	}
}
