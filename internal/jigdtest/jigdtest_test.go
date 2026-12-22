package jigdtest_test

import (
	"context"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

func TestStartLandTrunk(t *testing.T) {
	jd := jigdtest.Start(t)
	if _, err := jd.Request("start", map[string]any{"project": "x"}); err == nil {
		t.Fatal("una operación del jigd de la persona no sale")
	}
	project := jd.NewProject(map[string]string{"README.md": "# demo\n"})
	if tx := jd.Land(project, "", "segundo cambio", map[string]string{"a.txt": "a\n"}); tx != 2 {
		t.Fatalf("land en principal: @%d", tx)
	}
	jd.Call("trunk_create", map[string]any{"project": project, "name": "v1", "purpose": "prueba"})
	if tx := jd.Land(project, "v1", "cambio en v1", map[string]string{"b.txt": "b\n"}); tx != 2 {
		t.Fatalf("land en v1: v1@%d", tx)
	}
	lg, err := jigd.New(jd.Socket).Log(context.Background(), project, 0, 0, 10)
	if err != nil || lg.Tip != 2 {
		t.Fatalf("log: %+v %v", lg, err)
	}
}
