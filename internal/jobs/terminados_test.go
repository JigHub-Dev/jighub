package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Un trabajo terminado no se queda un día entero: a unos 25 por minuto eran casi 40 000 filas, que además iban en cada respaldo.
func TestLosTerminadosSeBorranALasDosHoras(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	encola, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i, hace := range []string{"3 hours", "1 hour"} {
		res, err := encola.Insert(ctx, RestackArgs{Number: i + 1}, &river.InsertOpts{Queue: "nadie"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE river_job SET state = 'completed', finalized_at = now() - $2::interval WHERE id = $1`, res.Job.ID, hace); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Job.ID)
	}
	rc, err := New(pool, store.New(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rc.StopAndCancel(stop)
	})
	hay := func(id int64) (n int) {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for end := time.Now().Add(60 * time.Second); hay(ids[0]) == 1; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("el de hace 3 horas sigue")
		}
	}
	if hay(ids[1]) != 1 {
		t.Error("el de hace 1 hora se borró: quien pidió una copia aún mira cómo acabó")
	}
}
