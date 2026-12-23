package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/riverqueue/river/rivertype"
)

// Lo que solo repasa se corta en cuanto el proceso empieza a apagarse y queda aplazado; lo demás conserva su contexto.
func TestCortarAlApagar(t *testing.T) {
	stopping, stop := context.WithCancel(context.Background())
	m := &cutMiddleware{stopping: stopping}
	run := func(kind string, inner func(context.Context) error) error {
		return m.Work(context.Background(), &rivertype.JobRow{Kind: kind}, inner)
	}
	boom := errors.New("fallo propio")
	if err := run(SweepSpaceArgs{}.Kind(), func(context.Context) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("sin apagar, el fallo pasa tal cual: %v", err)
	}

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- run(SweepSpaceArgs{}.Kind(), func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	<-started
	stop()
	var snooze *rivertype.JobSnoozeError
	select {
	case err := <-done:
		if !errors.As(err, &snooze) || snooze.Duration != 0 {
			t.Fatalf("cortado al apagar queda aplazado sin espera: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no soltó al empezar el apagado")
	}

	if err := run(FlushMailArgs{}.Kind(), func(ctx context.Context) error { return ctx.Err() }); err != nil {
		t.Fatalf("el correo termina lo suyo: %v", err)
	}
	if err := run(MigrateArgs{}.Kind(), func(ctx context.Context) error { return ctx.Err() }); err != nil {
		t.Fatalf("una migración conserva su plazo: %v", err)
	}
	if err := run(RefreshAllArgs{}.Kind(), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("lo que termina bien se da por hecho: %v", err)
	}
}

func TestCortablesSonTiposConAlcance(t *testing.T) {
	for kind := range cortables {
		if _, ok := jobScopes[kind]; !ok {
			t.Errorf("%q no es un tipo de trabajo conocido", kind)
		}
	}
}
