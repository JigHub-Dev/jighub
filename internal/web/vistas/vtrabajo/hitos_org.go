package vtrabajo

import (
	hoja "jighub/internal/roadmap"
	"jighub/internal/web/vistas/vbase"
	"slices"
)

// OrgMilestonesVM es el dato de la página.
type OrgMilestonesVM struct {
	vbase.Page
	Slug, Name string
	List       hoja.OrgMilestoneList
	Closed     bool // se ven los cerrados
	// Writable son los proyectos en los que quien mira puede tocar hitos.
	Writable []string
}

func orgDue(d *string) string {
	if d == nil {
		return ""
	}
	return *d
}

// canAny dice si de algún proyecto del hito puede cambiarlo quien mira.
func (vm OrgMilestonesVM) canAny(m hoja.OrgMilestone) bool {
	return slices.ContainsFunc(m.Projects, func(p hoja.OrgMilestoneProject) bool { return slices.Contains(vm.Writable, p.Project) })
}
