package tope

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Una dirección sin sesión tiene unos pocos turnos de lectura cara: la siguiente espera, y ni otra dirección ni una cuenta se
// enteran. Al soltar uno, vuelve a haber sitio.
func TestLecturasSinSesionPorDireccion(t *testing.T) {
	from := func(ip string) context.Context {
		return authz.WithActor(WithOrigin(context.Background(), ip), authz.Anonymous)
	}
	take := func(ctx context.Context) (func(), bool) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		return VisitorRead(ctx)
	}
	var held []func()
	defer func() {
		for _, f := range held {
			f()
		}
	}()
	for range VisitorReadsPerOrigin {
		release, ok := take(from("198.51.100.7"))
		if !ok {
			t.Fatalf("turno %d de %d: sin sitio", len(held)+1, VisitorReadsPerOrigin)
		}
		held = append(held, release)
	}
	if _, ok := take(from("198.51.100.7")); ok {
		t.Fatal("la dirección que ya tiene todos sus turnos tomó otro")
	}
	other, ok := take(from("198.51.100.8"))
	if !ok {
		t.Fatal("otra dirección se quedó sin turno")
	}
	other()
	account := authz.WithActor(WithOrigin(context.Background(), "198.51.100.7"), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	mine, ok := take(account)
	if !ok {
		t.Fatal("quien tiene cuenta no hace esta cola")
	}
	mine()
	held[0]()
	again, ok := take(from("198.51.100.7"))
	if !ok {
		t.Fatal("al soltar uno vuelve a haber sitio")
	}
	again()
}
