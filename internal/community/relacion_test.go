package community

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Lo que quien mira no puede saber no cuenta para la relación.
func TestHeldRelationOnlySaysWhatTheViewerMayKnow(t *testing.T) {
	cases := []struct {
		name                         string
		org                          authz.Role
		access                       []string
		private, orgSeen, accessSeen bool
		want                         Relation
	}{
		{"dueña a la vista", authz.RoleOwner, nil, false, true, false, RelMaintains},
		{"mantenedora a la vista", authz.RoleMaintainer, nil, false, true, false, RelMaintains},
		{"lectora de la organización", authz.RoleReader, nil, false, true, false, RelMember},
		{"pertenencia que no se ve", authz.RoleOwner, nil, false, false, false, RelNone},
		{"en privado el rol de la organización no cuenta", authz.RoleMaintainer, nil, true, true, false, RelNone},
		{"en privado el de dueña sí", authz.RoleOwner, nil, true, true, false, RelMaintains},
		{"acceso suelto que no se ve", authz.RoleNone, []string{"maintainer"}, false, true, false, RelNone},
		{"acceso suelto a la vista", authz.RoleNone, []string{"reader", "maintainer"}, false, false, true, RelMaintains},
		{"acceso de lectura a la vista", authz.RoleNone, []string{"reader"}, false, false, true, RelMember},
		{"sin nada", authz.RoleNone, nil, false, true, true, RelNone},
	}
	for _, c := range cases {
		if got := heldRelation(c.org, c.access, c.private, c.orgSeen, c.accessSeen); got != c.want {
			t.Errorf("%s: %q, quería %q", c.name, got, c.want)
		}
	}
}

// «Primera vez» va solo en lo primero; el puesto va en todo.
func TestRelationsFirstTimeOnlyOnTheFirstWriting(t *testing.T) {
	nuevo, fija := uuid.New(), uuid.New()
	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	r := &Relations{kind: "issue", key: "3",
		held:  map[uuid.UUID]Relation{fija: RelMaintains},
		first: map[uuid.UUID]firstWrite{nuevo: {kind: "issue", key: "3", at: t0}}}
	if got := r.Opened(&nuevo); got != RelFirstTime {
		t.Errorf("quien abre: %q", got)
	}
	if got := r.Comment(&nuevo, t0); got != RelFirstTime {
		t.Errorf("su primer comentario: %q", got)
	}
	if got := r.Comment(&nuevo, t0.Add(time.Minute)); got != RelNone {
		t.Errorf("su segundo comentario: %q", got)
	}
	if got := r.Comment(&fija, t0.Add(time.Hour)); got != RelMaintains {
		t.Errorf("quien mantiene: %q", got)
	}
	r.key = "4"
	if got := r.Opened(&nuevo); got != RelNone {
		t.Errorf("en otro issue: %q", got)
	}
	var vacio *Relations
	if vacio.Comment(&nuevo, t0) != RelNone || vacio.Opened(nil) != RelNone {
		t.Error("sin datos no se dice nada")
	}
}
