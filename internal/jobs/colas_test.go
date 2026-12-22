package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/dbtest"
)

func TestColas(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO river_job (kind, queue, state, attempt, max_attempts, args, finalized_at, errors)
		VALUES ('prueba', 'correo', 'discarded', 3, 3, '{}', now(),
		ARRAY['{"error":"no llegó a ana@example.com\n\u001b[31mfin","attempt":3,"at":"2026-01-01T00:00:00Z","trace":""}'::jsonb])
		RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	lista, err := ListDiscarded(ctx, pool, "prueba", 10)
	if err != nil || len(lista) != 1 || lista[0].ID != id {
		t.Fatalf("lista: %+v %v", lista, err)
	}
	if e := lista[0].Error; strings.Contains(e, "@") || strings.ContainsAny(e, "\n\x1b") || !strings.Contains(e, "«correo»") {
		t.Errorf("el error sale sin limpiar: %q", e)
	}
	if otra, err := ListDiscarded(ctx, pool, "otro", 10); err != nil || len(otra) != 0 {
		t.Errorf("otro tipo: %+v %v", otra, err)
	}
	cuentas, err := Queues(ctx, pool)
	if err != nil || len(cuentas) == 0 {
		t.Fatalf("colas: %+v %v", cuentas, err)
	}
	if err := Retry(ctx, pool, id); err != nil {
		t.Fatal(err)
	}
	if err := Retry(ctx, pool, id); !errors.Is(err, ErrNotDiscarded) {
		t.Errorf("reintentar dos veces: %v", err)
	}
}
