package api

import (
	"slices"
	"strings"
	"testing"
)

func TestRedAdviceAndOverlap(t *testing.T) {
	got := pathsTouched([]string{"src/a.go:10-40", "docs/", "src/b.go", "src/a"}, []string{"src/a.go", "docs/x.md"})
	if !slices.Equal(got, []string{"src/a.go:10-40", "docs/"}) {
		t.Errorf("cruce de rutas: %v", got)
	}
	red := &trunkRedJSON{Incident: 3}
	for _, c := range []struct {
		owner *incidentOwnerJSON
		want  string
	}{
		{nil, "toma antes el incidente"},
		{&incidentOwnerJSON{Handle: "ana", Stale: true}, "puedes relevarlo"},
		{&incidentOwnerJSON{Handle: "beto", Agent: "uno"}, "si no eres tú"},
		{&incidentOwnerJSON{Handle: "ana"}, "no lo arregles tú"},
	} {
		red.Owner = c.owner
		if s := redAdvice(red, "beto"); !strings.Contains(s, c.want) {
			t.Errorf("falta %q: %s", c.want, s)
		}
	}
}
