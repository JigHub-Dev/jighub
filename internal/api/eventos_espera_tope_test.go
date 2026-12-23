package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestEventWaitsCaps(t *testing.T) {
	var g eventWaits
	one := uuid.New()
	var leaves []func()
	for range eventsWaitsPerAccount {
		leave, ok := g.enter(one)
		if !ok {
			t.Fatal("antes del tope")
		}
		leaves = append(leaves, leave)
	}
	if _, ok := g.enter(one); ok {
		t.Fatal("pasó el tope por cuenta")
	}
	for g.total < eventsWaitsTotal {
		leave, ok := g.enter(uuid.New())
		if !ok {
			t.Fatal("antes del tope global")
		}
		leaves = append(leaves, leave)
	}
	if _, ok := g.enter(uuid.New()); ok {
		t.Fatal("pasó el tope global")
	}
	for _, leave := range leaves {
		leave()
	}
	if g.total != 0 || len(g.by) != 0 {
		t.Fatalf("no se soltó todo: %d %d", g.total, len(g.by))
	}
}
