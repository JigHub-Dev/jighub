package proposals

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/textos"
)

// Sin conexiones libres en la base no se sabe si alguien tiene la propuesta: se dice que jighub está ocupado, no que se está
// subiendo o uniendo. Con ella cogida de verdad, lo segundo.
func TestBusyLockDoesNotClaimAMergeInProgress(t *testing.T) {
	ctx := context.Background()
	var full atomic.Bool
	cfg := dbtest.Pool(t).Config()
	dial := cfg.ConnConfig.DialFunc
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if full.Load() {
			return nil, errors.New("no hay conexiones libres")
		}
		return dial(ctx, network, addr)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := &Service{pool: pool}
	lock := s.versionLock(uuid.New())
	inProgress := diTexto(textos.RevisionPropuestasSubiendoOUniendo)

	full.Store(true)
	if lock.LockWithin(100 * time.Millisecond) {
		t.Fatal("sin conexión no se puede coger")
	}
	var said *Error
	if err := lock.ocupada(inProgress); !errors.As(err, &said) || !said.Busy || said.Retry <= 0 || !strings.Contains(said.Msg, "ocupado") {
		t.Fatalf("sin conexión: %v", err)
	}

	full.Store(false)
	if !lock.LockWithin(time.Second) {
		t.Fatal("con conexión y libre se coge")
	}
	defer lock.Unlock()
	if lock.LockWithin(100 * time.Millisecond) {
		t.Fatal("ya está cogida")
	}
	if err := lock.ocupada(inProgress); err != error(inProgress) {
		t.Fatalf("cogida por otro: %v", err)
	}
}
