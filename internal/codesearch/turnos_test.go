package codesearch

import (
	"context"
	"testing"
	"time"
)

// Con un solo puesto, el segundo espera a que se suelte y se rinde cuando vence su plazo.
func TestTurnoDeIndexado(t *testing.T) {
	SetMaxIndexing(1)
	soltar, err := turno(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := turno(ctx); err == nil {
		t.Fatal("no debía haber puesto")
	}
	soltar()
	otro, err := turno(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	otro()
}
