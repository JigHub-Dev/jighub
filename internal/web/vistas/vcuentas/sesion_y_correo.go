package vcuentas

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

func sessionHoursValue(h int32) string {
	if h <= 0 {
		return ""
	}
	return strconv.Itoa(int(h))
}

// SessionAgeWallVM es lo que ve quien abre una organización con una sesión más vieja de lo que admite.
type SessionAgeWallVM struct {
	vbase.Page
	Org store.Organization
	// Confirm lleva a «Confirma que eres tú» y vuelve; vacío si la cuenta no tiene con qué confirmar.
	Confirm    string
	CanTurnOff bool
}
