package authz

import (
	"testing"

	"github.com/google/uuid"
)

// El techo de una instalación solo resta: permisos y proyectos de esa organización, y nada en las demás.
func TestTechoDeInstalacion(t *testing.T) {
	org, other, in, out := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	perms := map[Action]bool{ProjectRead: true, ProjectComment: true}
	sc := &TokenScope{Permissions: perms, Ceilings: map[uuid.UUID]Ceiling{org: {Permissions: map[Action]bool{ProjectRead: true}, Projects: map[uuid.UUID]bool{in: true}}}}
	project := func(o, p uuid.UUID) Resource { return Resource{Kind: KindProject, OrgID: o, ProjectID: p} }
	for name, c := range map[string]struct {
		act  Action
		res  Resource
		want bool
	}{
		"dentro":              {ProjectRead, project(org, in), true},
		"permiso fuera":       {ProjectComment, project(org, in), false},
		"proyecto fuera":      {ProjectRead, project(org, out), false},
		"organización entera": {OrgRead, Resource{Kind: KindOrg, OrgID: org}, false},
		"otra organización":   {ProjectComment, project(other, out), true},
	} {
		if got := tokenAllows(sc, c.act, c.res); got != c.want {
			t.Errorf("%s: %v, quería %v", name, got, c.want)
		}
	}
	if !sc.ProjectBounded(org) || sc.ProjectBounded(other) {
		t.Error("ProjectBounded solo donde hay límite de proyectos")
	}
}
