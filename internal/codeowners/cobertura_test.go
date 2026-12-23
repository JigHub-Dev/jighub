package codeowners

import (
	"slices"
	"testing"
	"time"
)

func TestCover(t *testing.T) {
	f := Parse("*.go @ana\n/api/ @beto\n/api/*.go @carla\n/no-hay/ @ana\n/sin/\n")
	c := f.Cover([]string{"main.go", "api/a.go", "api/b.md", "LEEME.md", "sin/x.go"})
	if c.Partial || c.Files != 5 || c.Unowned != 2 || !slices.Equal(c.Examples, []string{"LEEME.md", "sin/x.go"}) {
		t.Fatalf("%+v", c)
	}
	if len(c.Dead) != 1 || c.Dead[0].Line != 4 || len(c.Shadowed) != 0 {
		t.Fatalf("muertas %+v tapadas %+v", c.Dead, c.Shadowed)
	}
}

func TestCoverShadowed(t *testing.T) {
	c := Parse("/api/a.go @ana\n/api/ @beto\n").Cover([]string{"api/a.go"})
	if len(c.Dead) != 0 || len(c.Shadowed) != 1 || c.Shadowed[0].Rule.Line != 1 || c.Shadowed[0].By != 2 {
		t.Fatalf("%+v", c)
	}
}

func TestCoverWithoutTimeOrWholeFileSaysPartial(t *testing.T) {
	if c := Parse("*.go @ana\n").cover([]string{"a.go"}, time.Now().Add(-time.Second)); !c.Partial || len(c.Dead) != 0 {
		t.Fatalf("sin tiempo: %+v", c)
	}
	if c := Unread(0, "x").Cover([]string{"a.go"}); !c.Partial || c.Unowned != 0 {
		t.Fatalf("sin leer: %+v", c)
	}
}
