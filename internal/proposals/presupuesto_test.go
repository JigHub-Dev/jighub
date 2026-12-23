package proposals

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Un agente frenado por su presupuesto no propone ni sube versiones; el rechazo llega antes de tocar nada.
func TestAgenteFrenadoNoPropone(t *testing.T) {
	stop := errors.New("frenado")
	s := &Service{Brake: func(context.Context, uuid.UUID, *uuid.UUID) error { return stop }}
	bot := store.User{ID: uuid.New(), Kind: "agent"}
	if _, err := s.Create(context.Background(), store.Project{}, bot, Input{}); !errors.Is(err, stop) {
		t.Fatalf("proponer: %v", err)
	}
	if _, err := s.AddRevision(context.Background(), store.Project{}, bot, 1, Input{}); !errors.Is(err, stop) {
		t.Fatalf("subir versión: %v", err)
	}
	if err := s.braked(context.Background(), store.Project{}, uuid.New(), "user"); err != nil {
		t.Fatalf("a una persona no la frena: %v", err)
	}
}
