package accounts_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// hookSink es un jig de pega al que cada prueba le dice qué pasa en cada llamada (`n` es la número, desde 0).
type hookSink struct {
	calls []bool // lo mandado, en orden
	on    func(ctx context.Context, n int, public bool) error
}

func (h *hookSink) SetPublic(ctx context.Context, _, _ string, public bool) error {
	n := len(h.calls)
	h.calls = append(h.calls, public)
	if h.on == nil {
		return nil
	}
	return h.on(ctx, n, public)
}

// opened deja el proyecto de la prueba público en jighub sin pasar por jig, y olvida lo que apuntó el alta.
func opened(t *testing.T, e *env) {
	t.Helper()
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: e.proj.ID, Visibility: authz.VisPublic}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM jig_pending_closes`); err != nil {
		t.Fatal(err)
	}
}

// closeBehind cierra en jighub por otro camino, sin llamar a jig: el apunte lo deja la base.
func closeBehind(t *testing.T, e *env) {
	t.Helper()
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: e.proj.ID, Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
}

// Un cierre guardado mientras jig contestaba a la apertura se escribe en la misma pasada.
func TestCambioMientrasJigAbreSeVuelveAEscribir(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	opened(t, e)
	sink := &hookSink{on: func(_ context.Context, n int, _ bool) error {
		if n == 0 {
			closeBehind(t, e)
		}
		return nil
	}}
	e.svc.Sink = sink
	public, err := e.svc.ApplyVisibility(ctx, "", "web")
	if err != nil || public || !slices.Equal(sink.calls, []bool{true, false}) {
		t.Fatalf("debe cerrar tras abrir: %v %v %v", public, err, sink.calls)
	}
	if e.svc.ClosePending(ctx, "web") {
		t.Fatal("el cierre quedó confirmado y sigue apuntado")
	}
}

// Quien pidió abrir recibe lo que hay: si lo cerraron mientras jig contestaba, privado.
func TestAbrirDevuelveLoCerradoEntretanto(t *testing.T) {
	e := newEnv(t)
	sink := &hookSink{on: func(_ context.Context, n int, _ bool) error {
		if n == 0 {
			closeBehind(t, e)
		}
		return nil
	}}
	e.svc.Sink = sink
	out, err := e.svc.SetVisibility(context.Background(), e.caller(e.maint), e.proj, authz.VisPublic)
	if err != nil || out.Visibility != authz.VisPrivate || !slices.Equal(sink.calls, []bool{true, false}) {
		t.Fatalf("%s %v %v", out.Visibility, err, sink.calls)
	}
}

// Si ese segundo cierre falla, se dice, queda apuntado fuera de los tokens y repetir lo termina.
func TestCierreQueFallaTrasAbrirQuedaPendiente(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	opened(t, e)
	down := true
	sink := &hookSink{}
	sink.on = func(_ context.Context, n int, public bool) error {
		if n == 0 {
			closeBehind(t, e)
		}
		if !public && down {
			return errors.New("jigd caído")
		}
		return nil
	}
	e.svc.Sink = sink
	if _, err := e.svc.ApplyVisibility(ctx, "", "web"); err == nil {
		t.Fatal("el fallo tiene que verse")
	}
	if names, err := e.q.ListCutoffCloses(ctx); err != nil || !slices.Contains(names, "web") {
		t.Fatalf("el cierre debe quedar apuntado: %v %v", names, err)
	}
	down = false
	if left, err := e.svc.RetryPendingCloses(ctx); left != 0 || err != nil || sink.calls[len(sink.calls)-1] {
		t.Fatalf("al volver jig: %d %v %v", left, err, sink.calls)
	}
}

// plazoDePrueba es un contexto cuyo plazo vence cuando la prueba cierra vence, no a una hora.
type plazoDePrueba struct {
	context.Context
	vence chan struct{}
}

func (p plazoDePrueba) Done() <-chan struct{} { return p.vence }

func (p plazoDePrueba) Err() error {
	select {
	case <-p.vence:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// Un jig que no contesta a tiempo al abrir es un error y se le vuelve a cerrar; si tampoco se deja, queda apuntado.
func TestJigQueTardaAlAbrir(t *testing.T) {
	for _, closes := range []bool{true, false} {
		e := newEnv(t)
		opened(t, e)
		// El plazo vence cuando la apertura ya está en jig: antes no hay nada que esperar.
		limit := plazoDePrueba{context.Background(), make(chan struct{})}
		expire := sync.OnceFunc(func() { close(limit.vence) })
		sink := &hookSink{on: func(ctx context.Context, _ int, public bool) error {
			if public {
				expire()
				<-ctx.Done()
				return ctx.Err()
			}
			if !closes {
				return errors.New("jigd caído")
			}
			return nil
		}}
		e.svc.Sink = sink
		_, err := e.svc.ApplyVisibility(limit, "", "web")
		if err == nil || !slices.Equal(sink.calls, []bool{true, false}) {
			t.Fatalf("cierra=%v: %v %v", closes, err, sink.calls)
		}
		if pending := e.svc.ClosePending(context.Background(), "web"); pending == closes {
			t.Fatalf("cierra=%v: pendiente %v", closes, pending)
		}
	}
}

// Con el turno de otro no se escribe en jig: el cierre sigue apuntado, la pasada no se queda esperando y un turno vencido (su
// proceso murió) se toma.
func TestTurnoTomadoYVencido(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &hookSink{}
	e.svc.Sink = sink
	if err := e.q.AddPendingClose(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO jig_visibility_turns (jigd_project, holder, expires_at) VALUES ('web', gen_random_uuid(), now() + interval '1 minute')`); err != nil {
		t.Fatal(err)
	}
	if left, err := e.svc.RetryPendingCloses(ctx); left != 1 || err != nil || len(sink.calls) != 0 {
		t.Fatalf("con el turno de otro: %d %v %v", left, err, sink.calls)
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err := e.svc.ApplyVisibility(short, "", "web"); err == nil || len(sink.calls) != 0 || !e.svc.ClosePending(ctx, "web") {
		t.Fatalf("esperar sin conseguirlo es un error: %v %v", err, sink.calls)
	}
	// El turno ajeno no se suelta por haberlo pedido.
	if n := e.countOf(t, `SELECT count(*) FROM jig_visibility_turns`); n != 1 {
		t.Fatalf("turnos: %d", n)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE jig_visibility_turns SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if left, err := e.svc.RetryPendingCloses(ctx); left != 0 || err != nil || !slices.Equal(sink.calls, []bool{false}) {
		t.Fatalf("vencido: %d %v %v", left, err, sink.calls)
	}
	if n := e.countOf(t, `SELECT count(*) FROM jig_visibility_turns`); n != 0 {
		t.Fatalf("el turno no se soltó: %d", n)
	}
}
