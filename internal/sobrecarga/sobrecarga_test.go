package sobrecarga

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

func cuenta(id uuid.UUID) context.Context {
	return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
}

func negada(t *testing.T, b *Brake, ctx context.Context) *BusyError {
	t.Helper()
	_, _, err := b.Enter(ctx)
	var busy *BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("se esperaba *BusyError, fue %v", err)
	}
	if tope.RetryIn(err) != RetryAfter {
		t.Errorf("RetryIn = %v", tope.RetryIn(err))
	}
	return busy
}

func entra(t *testing.T, b *Brake, ctx context.Context) (context.Context, func()) {
	t.Helper()
	out, release, err := b.Enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return out, release
}

func TestTopePorCuentaYGlobal(t *testing.T) {
	b := New(Config{Jobs: 3, PerAccount: 2, Wait: 20 * time.Millisecond})
	ana, leo := uuid.New(), uuid.New()
	_, a1 := entra(t, b, cuenta(ana))
	_, a2 := entra(t, b, cuenta(ana))
	if busy := negada(t, b, cuenta(ana)); !busy.Mine || busy.Limit != 2 {
		t.Errorf("la cuenta llena: %+v", busy)
	}
	// Lo de un agente suyo cuenta en la cuenta de su responsable.
	if busy := negada(t, b, tope.ChargeTo(cuenta(uuid.New()), ana)); !busy.Mine {
		t.Errorf("el agente no contó contra su responsable: %+v", busy)
	}
	_, l1 := entra(t, b, cuenta(leo))
	if busy := negada(t, b, cuenta(leo)); busy.Mine || busy.Limit != 3 {
		t.Errorf("el servidor lleno: %+v", busy)
	}
	a1()
	a1() // soltar dos veces no regala sitio
	_, l2 := entra(t, b, cuenta(leo))
	negada(t, b, cuenta(uuid.New()))
	a2()
	l1()
	l2()
}

func TestSinCuentaSoloHayPlazo(t *testing.T) {
	b := New(Config{Jobs: 1, PerAccount: 1, Wait: time.Millisecond, Timeout: time.Hour})
	_, lleno := entra(t, b, cuenta(uuid.New()))
	defer lleno()
	for _, ctx := range []context.Context{context.Background(), cuenta(uuid.Nil)} {
		out, release := entra(t, b, ctx)
		if _, ok := out.Deadline(); !ok {
			t.Error("sin cuenta falta el plazo")
		}
		release()
	}
}

func TestCancelarMientrasSeEsperaNoDejaNadaCogido(t *testing.T) {
	b := New(Config{Jobs: 1, PerAccount: 1, Wait: time.Minute})
	ana := uuid.New()
	_, held := entra(t, b, cuenta(ana))
	ctx, cancel := context.WithCancel(cuenta(ana))
	done := make(chan error, 1)
	go func() {
		_, _, err := b.Enter(ctx)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("la espera cancelada no volvió")
	}
	held()
	b.mu.Lock()
	waiting, queued := b.waiting, len(b.by)
	b.mu.Unlock()
	if waiting != 0 || queued != 0 {
		t.Errorf("quedó en la cola: %d, %d cuentas", waiting, queued)
	}
	_, again := entra(t, b, cuenta(ana))
	again()
}

// Quien tiene sitio lo suelta aunque su petición se cancele o la ruta entre en pánico: release va con defer.
func TestPanicoConDeferSuelta(t *testing.T) {
	b := New(Config{Jobs: 1, PerAccount: 1, Wait: time.Millisecond})
	ana := uuid.New()
	func() {
		defer func() { _ = recover() }()
		_, release := entra(t, b, cuenta(ana))
		defer release()
		panic("ruta rota")
	}()
	_, release := entra(t, b, cuenta(ana))
	release()
}

func TestPlazoYAnidado(t *testing.T) {
	b := New(Config{Jobs: 1, PerAccount: 1, Wait: time.Millisecond, Timeout: 20 * time.Millisecond})
	ana := uuid.New()
	ctx, release := entra(t, b, cuenta(ana))
	defer release()
	_, inner := entra(t, b, ctx) // con uno en la mano no se pide otro
	inner()
	<-ctx.Done()
	if !TimedOut(ctx) {
		t.Errorf("causa = %v", context.Cause(ctx))
	}
	otra, cancel := context.WithCancel(context.Background())
	cancel()
	if TimedOut(otra) {
		t.Error("una petición cancelada no es un plazo vencido")
	}
}

func TestJoinReparteUnaRespuesta(t *testing.T) {
	b := New(Config{})
	ctx := context.Background()
	answer, publish, err := b.Join(ctx, "k")
	if answer != nil || publish == nil || err != nil {
		t.Fatal("la primera trabaja")
	}
	got := make(chan *Answer, 1)
	go func() {
		a, _, _ := b.Join(ctx, "k")
		got <- a
	}()
	for b.Following() == 0 {
		time.Sleep(time.Millisecond)
	}
	// Otra clave no espera a nadie.
	if a, p, _ := b.Join(ctx, "otra"); a != nil || p == nil {
		t.Fatal("otra clave compartió")
	} else {
		p(nil)
	}
	publish(&Answer{Body: []byte("uno")})
	publish(nil) // el defer de quien ya publicó
	if a := <-got; a == nil || string(a.Body) != "uno" {
		t.Fatalf("respuesta = %+v", a)
	}
	// Acabado el vuelo, la siguiente vuelve a trabajar.
	if a, p, _ := b.Join(ctx, "k"); a != nil || p == nil {
		t.Fatal("quedó la respuesta vieja")
	} else {
		p(nil)
	}
}

func TestJoinSinRespuestaYCancelado(t *testing.T) {
	b := New(Config{})
	_, publish, _ := b.Join(context.Background(), "k")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := b.Join(ctx, "k"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	got := make(chan bool, 1)
	go func() {
		a, p, err := b.Join(context.Background(), "k")
		got <- a == nil && p == nil && err == nil
	}()
	for b.Following() == 0 {
		time.Sleep(time.Millisecond)
	}
	publish(nil)
	if !<-got {
		t.Error("sin respuesta compartida, cada una hace la suya")
	}
}
