package community

// La salud de comunidad de los proyectos de una organización, junta: qué le falta a cada uno y qué se arregla una sola vez en
// el proyecto `perfil`. Solo entran los proyectos que quien mira mantiene (project.settings), como el «N de M» de cada uno.

import (
	"cmp"
	"slices"
	"strings"
)

// OrgHealthMax es cuántos proyectos se miran de una vez.
const OrgHealthMax = 100

// MissingStandard es un estándar que a un proyecto le falta.
type MissingStandard struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// ProjectHealth es un proyecto y lo que cumple.
type ProjectHealth struct {
	Project string            `json:"project"` // org/proyecto
	Met     int               `json:"met"`
	Total   int               `json:"total"`
	Missing []MissingStandard `json:"missing"`
}

// CommonMissing es un estándar y a cuántos proyectos les falta.
type CommonMissing struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Projects int    `json:"projects"`
	// Shared: se hereda del proyecto `perfil`, así que añadirlo allí lo arregla en todos.
	Shared bool `json:"shared"`
}

// OrgHealth es el resumen.
type OrgHealth struct {
	Projects []ProjectHealth `json:"projects"` // primero los que más les falta
	Missing  []CommonMissing `json:"missing"`  // primero lo que falta en más proyectos
	More     bool            `json:"more,omitempty"`
}

// SharedStandard dice si el estándar lo puede dar el proyecto `perfil` a los demás.
func SharedStandard(key string) bool {
	return Inheritable(key) || key == "plantillas-issue" || key == "plantilla-propuesta"
}

// NewProjectHealth resume los estándares de un proyecto.
func NewProjectHealth(name string, list []Standard) ProjectHealth {
	h := ProjectHealth{Project: name, Met: StandardsDone(list), Total: len(list), Missing: []MissingStandard{}}
	for _, s := range list {
		if !s.Done {
			h.Missing = append(h.Missing, MissingStandard{Key: s.Key, Label: s.Label})
		}
	}
	return h
}

// SumOrgHealth ordena los proyectos y suma lo que falta.
func SumOrgHealth(projects []ProjectHealth, more bool) OrgHealth {
	out := OrgHealth{Projects: append([]ProjectHealth{}, projects...), Missing: []CommonMissing{}, More: more}
	slices.SortStableFunc(out.Projects, func(a, b ProjectHealth) int {
		return cmp.Or(cmp.Compare(len(b.Missing), len(a.Missing)), strings.Compare(a.Project, b.Project))
	})
	at := map[string]int{}
	for _, p := range projects {
		for _, m := range p.Missing {
			i, seen := at[m.Key]
			if !seen {
				i = len(out.Missing)
				at[m.Key] = i
				out.Missing = append(out.Missing, CommonMissing{Key: m.Key, Label: m.Label, Shared: SharedStandard(m.Key)})
			}
			out.Missing[i].Projects++
		}
	}
	slices.SortStableFunc(out.Missing, func(a, b CommonMissing) int {
		return cmp.Or(cmp.Compare(b.Projects, a.Projects), strings.Compare(a.Key, b.Key))
	})
	return out
}
