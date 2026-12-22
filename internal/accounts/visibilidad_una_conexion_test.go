package accounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
)

// askingSink consulta la base dentro de la llamada, como el cliente por red al pedir su token, y mira qué retiene quien llama.
type askingSink struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *store.Queries
}

func (a askingSink) SetPublic(ctx context.Context, _, project string, _ bool) error {
	if n := a.pool.Stat().AcquiredConns(); n != 0 {
		a.t.Errorf("se llama a jig con %d conexiones tomadas", n)
	}
	if _, err := a.pool.Exec(ctx, "SELECT 1 FROM projects WHERE jigd_project = $1 FOR UPDATE NOWAIT", project); err != nil {
		a.t.Errorf("se llama a jig con las filas bloqueadas: %v", err)
	}
	_, err := a.q.ListPendingCloses(ctx)
	return err
}

// La llamada a jig va sin transacción: ni filas bloqueadas ni conexión tomada.
func TestAplicarVisibilidadNoRetieneNada(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := e.pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	q := store.New(db.Joined{Pool: one})
	svc := accounts.New(one, authz.New(q))
	svc.Sink = askingSink{t, one, q}
	if _, err := svc.ApplyVisibility(ctx, "", e.proj.JigdProject); err != nil {
		t.Fatal(err)
	}
}
