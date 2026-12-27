package db_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Tras una oleada de visitas se cierran las conexiones que sobran y las que quedan son de las de antes, no otras nuevas. Los tiempos
// del pool, cien veces más cortos.
func TestTrasUnaOleadaQuedanPocasConexiones(t *testing.T) {
	const escala, oleada, quedan = 100, 15, 6
	ctx := context.Background()
	real, err := db.Connect(ctx, dbtest.Pool(t).Config().ConnString(), db.KeepWarm())
	if err != nil {
		t.Fatal(err)
	}
	cfg := real.Config()
	real.Close()
	cfg.HealthCheckPeriod /= escala
	cfg.MaxConnIdleTime /= escala
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var wg sync.WaitGroup
	for range oleada {
		wg.Go(func() {
			if _, err := pool.Exec(ctx, "SELECT pg_sleep(0.3)"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	abiertas := pool.Stat().NewConnsCount()
	if abiertas < oleada {
		t.Fatalf("la oleada abrió %d conexiones", abiertas)
	}
	time.Sleep(5 * time.Minute / escala)
	if s := pool.Stat(); s.TotalConns() != quedan || s.NewConnsCount() != abiertas {
		t.Fatalf("quedan %d conexiones y se abrieron %d más", s.TotalConns(), s.NewConnsCount()-abiertas)
	}
}
