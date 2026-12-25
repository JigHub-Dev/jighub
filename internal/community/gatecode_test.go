package community_test

import (
	"testing"

	"jighub/internal/community"
)

// Los errores de la puerta llevan un código estable y siguen siendo errores para mostrar tal cual.
func TestGateErrorCodes(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	if _, err := e.svc.SetLimit(e.ctx, e.proj, e.ana, community.LimitMembersOnly, "24h", 0, ""); err != nil {
		t.Fatal(err)
	}
	err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment)
	if !community.IsUser(err) || community.GateCode(err) != community.CodeInteractionLimited {
		t.Fatalf("límite: IsUser=%v código=%q", community.IsUser(err), community.GateCode(err))
	}
	if _, err := e.svc.LiftLimit(e.ctx, e.proj, e.ana); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetPolicy(e.ctx, e.proj, e.ana, community.OffPolicy()); err != nil {
		t.Fatal(err)
	}
	err = e.svc.Gate(e.ctx, e.proj, e.beto, community.ActPropose)
	if !community.IsUser(err) || community.GateCode(err) != community.CodeParticipationClosed {
		t.Fatalf("interruptor: IsUser=%v código=%q", community.IsUser(err), community.GateCode(err))
	}
	if c := community.GateCode(community.ErrNotFound); c != "" {
		t.Errorf("un error sin código no inventa uno: %q", c)
	}
}

// Con los comentarios de fuera apagados tampoco se abren discusiones, aunque su casilla siga marcada.
func TestSinComentariosDeFueraNoHayDiscusiones(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	pol := community.DefaultPolicy()
	pol.CommentsNonMembers = false
	if _, err := e.svc.SetPolicy(e.ctx, e.proj, e.ana, pol); err != nil {
		t.Fatal(err)
	}
	err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActDiscussion)
	if community.GateCode(err) != community.CodeParticipationClosed {
		t.Fatalf("quien es de fuera no abre discusiones: %v", err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.ana, community.ActDiscussion); err != nil {
		t.Fatalf("quien mantiene sí: %v", err)
	}
}
