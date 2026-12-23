package web

import (
	"context"
	"testing"

	"jighub/internal/store"
)

type cuentaConsultas struct {
	store.Querier
	N int `json:"-"`
}

func (q *cuentaConsultas) GetUserByHandle(context.Context, string) (store.User, error) {
	q.N++
	return store.User{Kind: "agent"}, nil
}

// El responsable de un agente se averigua una vez por petición, no una por comentario ni por hilo.
func TestResponsableUnaVezPorAgente(t *testing.T) {
	q := &cuentaConsultas{}
	s := &Server{q: q}
	ctx := context.Background()
	de := s.responsables(ctx, nil)
	for range 3 {
		s.conResponsablesJSON(ctx, de, jsonThread{Comments: []jsonComment{{Author: "bot", Agent: true}, {Author: "bot", Agent: true}, {Author: "ana"}}})
	}
	if q.N != 1 {
		t.Errorf("consultas por el mismo agente: %d, se esperaba 1", q.N)
	}
}
