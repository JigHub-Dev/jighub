package jigd

import (
	"context"
	"testing"
	"time"
)

// Una lectura cancelada se suelta sin esperar al plazo de jig, y no cuenta como caída.
func TestCancelarSueltaUnaLectura(t *testing.T) {
	asked, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		close(asked)
		<-release
		return map[string]any{}, nil
	})
	c.wait = 30 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Projects(ctx); done <- err }()
	<-asked
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("una lectura cancelada no puede salir bien")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("seguía esperando a jig con el contexto cancelado")
	}
	if c.downSince.Load() != 0 {
		t.Fatal("cancelar no dice que jig esté caído")
	}
}
