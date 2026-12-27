package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
)

// ReplyTemplatesVM es la pantalla de plantillas de un proyecto o de una organización.
type ReplyTemplatesVM struct {
	vbase.Page
	Nav       *vbase.ProjectSettingsVM // las secciones de ajustes del proyecto, para quien las abre
	Of        string                   // el nombre del proyecto o de la organización
	Org       bool
	Base      string // la dirección de la pantalla, sin barra final
	CanManage bool
	Rows      []ReplyRow
	Max       int
	MaxTitle  int
	MaxBody   int
	NewTitle  string
	NewBody   string
	NewError  string
	EditError map[string]string
}
