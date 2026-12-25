package cortejigd_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/cortejigd"
	"jighub/internal/dbtest"
	"jighub/internal/timbre"
)

type avisa struct{ subs chan string }

func (a avisa) Call(_ context.Context, _ string, args map[string]any, _ any) error {
	if s, _ := args["sub"].(string); s == "ana" {
		a.subs <- s
	}
	return nil
}

// Sin nada que cortar no se pregunta a la base; un corte apuntado sale al momento.
func TestSinCortesNoPregunta(t *testing.T) {
	pool := dbtest.Pool(t)
	contado, consultas := dbtest.Contado(t, pool)
	ctx, parar := context.WithCancel(context.Background())
	bell := timbre.Nuevo(pool)
	c := &cortejigd.Cortes{DB: contado, JigD: avisa{make(chan string, 10)}, Timbre: bell}
	fin := make(chan struct{}, 2)
	go func() { bell.Run(ctx); fin <- struct{}{} }()
	go func() { c.Run(ctx); fin <- struct{}{} }()
	defer func() { parar(); <-fin; <-fin }()
	for i := 0; !bell.Vivo(); i++ {
		if i > 500 {
			t.Fatal("el timbre no escucha")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond) // lo del arranque
	consultas.Tomar("")
	time.Sleep(3 * time.Second)
	if q := consultas.Tomar(""); len(q) != 0 {
		t.Errorf("en 3 segundos sin cortes hizo %d consultas: %q", len(q), q)
	}
	if err := cortejigd.Encolar(ctx, pool, "ana"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.JigD.(avisa).subs:
	case <-time.After(time.Second):
		t.Fatal("el corte apuntado no salió en un segundo")
	}
}
