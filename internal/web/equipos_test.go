package web

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

func TestArbolDeEquiposYPadresPosibles(t *testing.T) {
	row := func(slug string, parent *store.ListTeamsRow) store.ListTeamsRow {
		r := store.ListTeamsRow{ID: uuid.New(), Slug: slug, Name: slug}
		if parent != nil {
			r.ParentTeamID = &parent.ID
		}
		return r
	}
	a := row("a", nil)
	b := row("b", &a)
	c := row("c", &b)
	d := row("d", &c)
	x := row("x", nil)
	y := row("y", &x)
	rows := []store.ListTeamsRow{a, b, c, d, x, y}

	tree := teamTree(rows)
	if len(tree) != 2 || len(tree[0].Children) != 1 || tree[0].Children[0].Children[0].Children[0].Slug != "d" {
		t.Fatalf("árbol: %+v", tree)
	}
	names := func(list []store.ListTeamsRow) (out string) {
		for _, r := range list {
			out += r.Slug
		}
		return out
	}
	// x lleva un nivel debajo: cabe bajo a, b y c, no bajo d (serían seis) ni bajo sí mismo o y.
	if got := names(parentOptions(rows, x.ID)); got != "abc" {
		t.Errorf("padres de x: %q", got)
	}
	// b no puede colgar de sí mismo ni de lo que cuelga de él.
	if got := names(parentOptions(rows, b.ID)); got != "axy" {
		t.Errorf("padres de b: %q", got)
	}
}
