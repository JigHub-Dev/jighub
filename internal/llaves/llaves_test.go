package llaves_test

import (
	"bytes"
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/llaves"
	"jighub/internal/rotarsecreto"
)

// Lo guardado sobrevive a cambiar la clave maestra; renovarlo da otra.
func TestSobreviveALaRotacion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	old, current := bytes.Repeat([]byte{51}, 32), bytes.Repeat([]byte{52}, 32)
	derive := func(master []byte) ([]byte, error) { return append([]byte("de:"), master...), nil }
	first, err := llaves.Cargar(ctx, pool, old, llaves.Baja, derive)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if in, err := rotarsecreto.Rotar(ctx, tx, old, current); err != nil || in.Secretos != 1 {
		t.Fatalf("rotar: %+v %v", in, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := llaves.Cargar(ctx, pool, current, llaves.Baja, derive)
	if err != nil || !bytes.Equal(again, first) {
		t.Fatalf("tras rotar cambia: %v", err)
	}
	if err := llaves.Renovar(ctx, pool, current, llaves.Baja, derive); err != nil {
		t.Fatal(err)
	}
	fresh, err := llaves.Cargar(ctx, pool, current, llaves.Baja, derive)
	if err != nil || bytes.Equal(fresh, first) {
		t.Fatalf("renovada es otra: %v", err)
	}
}
