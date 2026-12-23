package vadmin

import (
	"jighub/internal/aviso"
	"jighub/internal/web/vistas/vbase"
)

// AnnouncementAdminVM es la pantalla de administración.
type AnnouncementAdminVM struct {
	vbase.Page
	Current        *aviso.Announcement // nil: no hay ninguno
	State          string              // «Programado», «A la vista» o «Terminado»
	IncidentTitle  string
	Incidents      []aviso.Incident
	Text           string
	Starts, Ends   string
	IncidentChosen string
}
