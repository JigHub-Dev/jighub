package community

// Lo que espera respuesta en los proyectos de una organización: lo de cada uno (AwaitingReply), junto.

import (
	"cmp"
	"slices"
)

const (
	// OrgAwaitingProjects es cuántos proyectos se miran de una vez.
	OrgAwaitingProjects = 100
	// OrgAwaitingMax es cuántas cosas se devuelven.
	OrgAwaitingMax = 100
)

// ProjectAwaiting es algo que espera, con su proyecto.
type ProjectAwaiting struct {
	Project string // org/proyecto
	Awaiting
}

// MergeAwaiting junta lo de varios proyectos, lo que más lleva primero, y corta en OrgAwaitingMax. more: alguno ya venía
// cortado o quedaron proyectos sin mirar.
func MergeAwaiting(list []ProjectAwaiting, more bool) ([]ProjectAwaiting, bool) {
	slices.SortStableFunc(list, func(a, b ProjectAwaiting) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Project, b.Project), cmp.Compare(a.Number, b.Number))
	})
	if len(list) > OrgAwaitingMax {
		return list[:OrgAwaitingMax], true
	}
	return list, more
}
