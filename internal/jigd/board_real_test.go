package jigd_test

import (
	"context"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

// El tablero con un reparo abierto, tal como lo manda un jigd de verdad: los reparos se piden aparte. Las carpetas y las zonas
// calientes son del jigd de la persona: el del servidor las da vacías.
func TestRealBoardWithConcerns(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("jig", map[string]string{"src/a.go": "package a\n"})
	tx := jd.Land("jig", "", "primer cambio", map[string]string{"src/b.go": "package a\n"})
	jd.Call("note", map[string]any{"project": "jig", "tx": tx, "kind": "review-concern", "text": "ojo con esto", "agent": "bea"})

	b, err := jigd.New(jd.Socket).Board(context.Background(), "jig")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Folders) != 0 || len(b.HotZones) != 0 {
		t.Errorf("carpetas en el servidor: %+v %+v", b.Folders, b.HotZones)
	}
	if len(b.Concerns) != 1 || b.Concerns[0].Tx != tx || b.Concerns[0].By != "bea" || b.Concerns[0].Time == 0 {
		t.Errorf("reparos: %+v", b.Concerns)
	}
}
