package issues_test

import (
	"testing"

	"jighub/internal/issues"
)

// Lo que String() escribe se vuelve a leer igual: si un filtro se pierde ahí, se pierde en los enlaces y en lo guardado.
func TestStringConservaQuienAbrio(t *testing.T) {
	for in, want := range map[string]string{
		"is:persona": "is:persona", "is:humano": "is:persona", "is:person": "is:persona",
		"is:agente": "is:agente", "is:agent": "is:agente", "is:open is:persona login": "is:open is:persona login",
	} {
		got := issues.ParseQuery(in).String()
		if got != want || issues.ParseQuery(got).AuthorKind != issues.ParseQuery(in).AuthorKind {
			t.Errorf("%q: %q, quería %q", in, got, want)
		}
	}
}
