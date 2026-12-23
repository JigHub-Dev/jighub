package vcodigo

import (
	"jighub/internal/deployments"
	"jighub/internal/web/vistas/vbase"
)

// OrgEnvsVM es la página de entornos de la organización.
type OrgEnvsVM struct {
	vbase.OrgVM
	List      []deployments.OrgEnvironment
	Truncated bool
}
