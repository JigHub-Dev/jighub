package tope

import (
	"context"
	"testing"
	"time"

	"jighub/internal/authz"
)

// Mientras alguien con cuenta espera porque no hay hueco, las visitas sin sesión no toman ninguno.
func TestCuentasDelante(t *testing.T) {
	p := AccountsFirst(1, 1, time.Minute)
	anon := authz.WithActor(WithOrigin(context.Background(), "192.0.2.1"), authz.Anonymous)
	held, ok := p.TryAcquire(context.Background())
	if !ok {
		t.Fatal("sin hueco al empezar")
	}
	got := make(chan func())
	go func() {
		release, _ := p.Acquire(context.Background())
		got <- release
	}()
	for p.waiting() == 0 {
		time.Sleep(time.Millisecond)
	}
	held()
	if _, ok := p.TryAcquire(anon); ok { // o la visita llega antes que quien esperaba y se le niega, o ya lo tiene él
		t.Fatal("una visita sin sesión se coló")
	}
	release := <-got
	if release == nil {
		t.Fatal("quien esperaba se quedó sin hueco")
	}
	release()
	mine, ok := p.TryAcquire(anon)
	if !ok {
		t.Fatal("sin nadie delante, la visita no pudo")
	}
	mine()
}

// Quien deja de esperar deja también de ir delante.
func TestCuentasDelanteSeRinde(t *testing.T) {
	p := AccountsFirst(2, 1, time.Minute)
	anon := authz.WithActor(WithOrigin(context.Background(), "192.0.2.1"), authz.Anonymous)
	one, _ := p.TryAcquire(context.Background())
	two, _ := p.TryAcquire(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Acquire(ctx)
	}()
	for p.waiting() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	one()
	mine, ok := p.TryAcquire(anon)
	if !ok || p.waiting() != 0 {
		t.Fatal("quedó contado quien ya no espera")
	}
	mine()
	two()
}

func (p *Pool) waiting() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ahead
}
