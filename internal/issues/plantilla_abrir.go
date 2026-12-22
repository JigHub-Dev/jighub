package issues

import (
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/labels"
)

// Lo que pone una plantilla al abrir un issue, igual para la web y para la API. La descripción de una con formulario la
// compone Compose.

// LabelIDs son las etiquetas de la plantilla que existen en el proyecto (las demás se ignoran).
func (t Template) LabelIDs(all []labels.Label) []uuid.UUID {
	var out []uuid.UUID
	for _, want := range t.Labels {
		i := slices.IndexFunc(all, func(l labels.Label) bool { return strings.EqualFold(l.Name, want) })
		if i < 0 { // la plantilla nombra una que se fusionó en otra
			i = slices.IndexFunc(all, func(l labels.Label) bool { return l.Is(want) })
		}
		if i >= 0 && !slices.Contains(out, all[i].ID) {
			out = append(out, all[i].ID)
		}
	}
	return out
}

// AssigneesAmong son los responsables de la plantilla que pueden serlo en el proyecto.
func (t Template) AssigneesAmong(people []Candidate) []string {
	var out []string
	for _, want := range t.Assignees {
		for _, c := range people {
			if strings.EqualFold(strings.TrimPrefix(want, "@"), c.Name) {
				out = append(out, c.Name)
				break
			}
		}
	}
	return out
}
