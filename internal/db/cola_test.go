package db_test

import (
	"context"
	"sync"
	"testing"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Una tanda de la cola espera turno en unas pocas conexiones en vez de abrir una por pregunta.
func TestElPoolDeLaColaEsPequeno(t *testing.T) {
	ctx := context.Background()
	pool, err := db.ForQueue(ctx, dbtest.Pool(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := pool.Exec(ctx, "SELECT pg_sleep(0.02)"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := pool.Stat().TotalConns(); n > db.ColaConns {
		t.Fatalf("abrió %d conexiones", n)
	}
}
