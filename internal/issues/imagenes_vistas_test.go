package issues_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/issues"
)

// Solo cuentan las imágenes que la ficha pinta: ni las de un comentario HTML, ni las de código, ni las de fuera.
func TestShownImages(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	ref := func(id uuid.UUID) string { return "![imagen](-/imagen/" + id.String() + ")" }
	for _, c := range []struct {
		raw  string
		want []uuid.UUID
	}{
		{"sin imágenes", nil},
		{ref(a) + " y " + ref(b) + " y otra vez " + ref(a), []uuid.UUID{a, b}},
		{"<!-- " + ref(a) + " -->\n\n" + ref(b), []uuid.UUID{b}},
		{"`" + ref(a) + "`\n\n```\n" + ref(b) + "\n```", nil},
		{"![x](https://example.com/-/imagen/" + a.String() + ")", nil},
		{"ver -/imagen/" + a.String(), nil},
	} {
		if got := issues.ShownImages(context.Background(), c.raw); !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, quería %v", c.raw, got, c.want)
		}
	}
}
