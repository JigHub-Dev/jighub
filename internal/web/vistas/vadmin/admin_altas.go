package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// AdminSignupVM es la página de altas.
type AdminSignupVM struct {
	vbase.Page
	Effective  string // lo que rige, explicado
	Configured string // JIGHUB_SIGNUP
	Policy     string // lo puesto aquí
	Policies   []vbase.AuditOption
	Domains    string // lo puesto aquí, uno por línea
	Blocked    string
	ConfDoms   []string // JIGHUB_SIGNUP_DOMAINS
	ConfBlock  []string // JIGHUB_SIGNUP_BLOCKED_DOMAINS
	Places     string
	Today      string
	Error      string
}
