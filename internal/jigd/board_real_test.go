package jigd_test

import (
	"context"
	"encoding/json"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

// El tablero con borradores, una zona caliente y un reparo abierto, tal como lo manda un jigd de verdad: las zonas de `board`
// llegan como objetos y los reparos se piden aparte.
func TestRealBoardWithDraftsHotZonesAndConcerns(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("jig", map[string]string{"src/a.go": "package a\n"})
	tx := jd.Land("jig", "", "primer cambio", map[string]string{"src/b.go": "package a\n"})
	for _, agent := range []string{"ana", "bea"} {
		var st struct{ Folder, Path string }
		if err := json.Unmarshal(jd.Call("start", map[string]any{"project": "jig", "task": "tocar src", "agent": agent}), &st); err != nil {
			t.Fatal(err)
		}
		jigdtest.Write(t, st.Path, map[string]string{"src/" + agent + ".go": "package a\n"})
		jd.Call("photo", map[string]any{"folder": st.Folder, "agent": agent})
	}
	jd.Call("note", map[string]any{"project": "jig", "tx": tx, "kind": "review-concern", "text": "ojo con esto", "agent": "bea"})

	b, err := jigd.New(jd.Socket).Board(context.Background(), "jig")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Folders) != 2 {
		t.Fatalf("carpetas: %+v", b.Folders)
	}
	if len(b.HotZones) != 1 || b.HotZones[0].Zone == "" || len(b.HotZones[0].Folders) != 2 || b.HotZones[0].Folders[0].Agent == "" {
		t.Errorf("zonas calientes: %+v", b.HotZones)
	}
	if len(b.Concerns) != 1 || b.Concerns[0].Tx != tx || b.Concerns[0].By != "bea" || b.Concerns[0].Time == 0 {
		t.Errorf("reparos: %+v", b.Concerns)
	}
}
