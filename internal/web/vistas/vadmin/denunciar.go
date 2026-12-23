package vadmin

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
)

// PublicReportVM es el formulario de /reportar.
type PublicReportVM struct {
	vbase.Page
	Address string
	Reasons []community.Reason
	Reason  string
	Detail  string
	Contact string
	Sent    bool
	Anon    bool
	Error   string
}
