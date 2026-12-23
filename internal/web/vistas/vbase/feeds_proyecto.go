package vbase

import (
	"jighub/internal/authz"
)

// publicProject dice si la página es de un proyecto público: lo único que ofrece insignias y feeds sin cuenta.
func PublicProject(p Page) bool {
	return p.Proj != nil && p.Proj.Project.Visibility == authz.VisPublic
}
