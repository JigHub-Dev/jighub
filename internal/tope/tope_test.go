package tope

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

func TestPoolCapsTotalAndPerPerson(t *testing.T) {
	p := New(3, 2, 20*time.Millisecond)
	ctx := context.Background()
	ana, bea := uuid.New(), uuid.New()
	r1, ok1 := p.acquire(ctx, ana, true, false)
	_, ok2 := p.acquire(ctx, ana, true, false)
	if !ok1 || !ok2 {
		t.Fatal("los dos primeros huecos debían estar libres")
	}
	if _, ok := p.acquire(ctx, ana, true, false); ok {
		t.Fatal("una persona no puede pasar de su máximo")
	}
	if _, ok := p.acquire(ctx, bea, true, false); !ok {
		t.Fatal("otra persona debía encontrar hueco")
	}
	if _, ok := p.acquire(ctx, uuid.New(), true, false); ok {
		t.Fatal("no se puede pasar del total")
	}
	r1()
	r1() // soltar dos veces no regala huecos
	if _, ok := p.acquire(ctx, uuid.New(), true, false); !ok {
		t.Fatal("al soltar debía haber un hueco")
	}
	if _, ok := p.acquire(ctx, uuid.New(), true, false); ok {
		t.Fatal("soltar dos veces liberó dos huecos")
	}
}

func TestPoolWaitsForReleaseAndContext(t *testing.T) {
	p := New(1, 1, 5*time.Second)
	rel, _ := p.acquire(context.Background(), uuid.New(), true, false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, ok := p.acquire(ctx, uuid.New(), true, false); ok {
		t.Fatal("con el contexto vencido no hay hueco")
	}
	time.AfterFunc(20*time.Millisecond, rel)
	if _, ok := p.acquire(context.Background(), uuid.New(), true, false); !ok {
		t.Fatal("debía tomar el hueco al soltarse")
	}
}

func TestPoolKeepsRoomForAccounts(t *testing.T) {
	p := New(3, 1, 10*time.Millisecond)
	ctx := context.Background()
	for i := range 2 {
		if _, ok := p.acquire(ctx, uuid.New(), true, true); !ok {
			t.Fatalf("visitante %d sin hueco", i)
		}
	}
	if _, ok := p.acquire(ctx, uuid.New(), true, true); ok {
		t.Fatal("los visitantes no pueden ocupar todos los huecos")
	}
	if _, ok := p.acquire(ctx, uuid.New(), true, false); !ok {
		t.Fatal("quien tiene cuenta debía encontrar el hueco reservado")
	}
}

func TestCargoAlResponsable(t *testing.T) {
	agent, person := uuid.New(), uuid.New()
	ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: agent, Kind: "agent"} })
	if who, known, anon := Who(ChargeTo(ctx, person)); who != person || !known || anon {
		t.Fatalf("Who = %v %v %v", who, known, anon)
	}
}
