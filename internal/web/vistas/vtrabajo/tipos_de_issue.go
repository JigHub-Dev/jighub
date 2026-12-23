package vtrabajo

import (
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
)

// OrgTypesVM es el dato de la página.
type OrgTypesVM struct {
	vbase.OrgVM
	IssueTypes []issues.Type
}
