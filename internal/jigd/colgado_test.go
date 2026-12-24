package jigd

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Con jigd sin contestar, una petición que hace varias lecturas espera el plazo una vez, no una por lectura.
func TestUnJigdColgadoSoloSeEsperaUnaVezPorPeticion(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		<-release
		return map[string]any{}, nil
	})
	c.timeout = 300 * time.Millisecond
	ctx, tm := WithTiming(context.Background())
	for i := range 4 {
		if _, err := c.Log(ctx, "p", 0, 0, 1); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("lectura %d: %v", i, err)
		}
	}
	if n, waited := tm.Calls(); n != 1 || waited > time.Second {
		t.Fatalf("se esperó %d veces, %s", n, waited)
	}
	// Otra petición a continuación tampoco espera: jigd no ha contestado a nadie.
	other, again := WithTiming(context.Background())
	if _, err := c.Log(other, "p", 0, 0, 1); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if n, _ := again.Calls(); n != 0 {
		t.Fatalf("otra petición volvió a esperar: %d", n)
	}
	// Pasado el momento, se vuelve a preguntar: puede haber vuelto.
	c.stalledAt.Store(0)
	other, again = WithTiming(context.Background())
	_, _ = c.Log(other, "p", 0, 0, 1)
	if n, _ := again.Calls(); n != 1 {
		t.Fatalf("la petición siguiente no preguntó: %d", n)
	}
	// Un plazo corto de quien llama no marca a jigd como colgado.
	c.stalledAt.Store(0)
	short, third := WithTiming(context.Background())
	brief, cancel := context.WithTimeout(short, 30*time.Millisecond)
	defer cancel()
	_, _ = c.Log(brief, "p", 0, 0, 1)
	_, _ = c.Log(short, "p", 0, 0, 1)
	if n, _ := third.Calls(); n != 2 {
		t.Fatalf("un plazo corto de quien llama cortó las siguientes: %d", n)
	}
}
