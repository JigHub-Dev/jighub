package community

import (
	"testing"

	"github.com/google/uuid"
)

func TestNuevoEnElProyecto(t *testing.T) {
	id := uuid.New()
	cases := []struct {
		name     string
		rel      Relations
		newcomer bool
	}{
		{"sin nada", Relations{}, true},
		{"mantiene", Relations{held: map[uuid.UUID]Relation{id: RelMaintains}}, false},
		{"ha colaborado", Relations{held: map[uuid.UUID]Relation{id: RelContributor}}, false},
		{"escribió en otro sitio y aún no en ninguna página", Relations{first: map[uuid.UUID]firstWrite{id: {kind: "issue", key: "1"}}}, false},
		{"lo primero suyo es esta página", Relations{kind: "issue", key: "2", first: map[uuid.UUID]firstWrite{id: {kind: "issue", key: "2"}}}, true},
		{"lo primero suyo fue otra", Relations{kind: "issue", key: "2", first: map[uuid.UUID]firstWrite{id: {kind: "issue", key: "1"}}}, false},
	}
	for _, c := range cases {
		if got := c.rel.newcomer(id); got != c.newcomer {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
