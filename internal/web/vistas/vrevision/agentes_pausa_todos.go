package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// anyManaged dice si en la lista hay algún agente que quien mira gestiona y que siga activo.
func AnyManaged(rows []vbase.AgentRow) bool {
	for _, a := range rows {
		if a.Href != "" && !a.User.DisabledAt.Valid {
			return true
		}
	}
	return false
}

// anyStoppable dice si en la lista hay algún agente que quien mira gestiona y que todavía no esté frenado.
func AnyStoppable(rows []vbase.AgentRow) bool {
	for _, a := range rows {
		if a.Href != "" && !a.User.DisabledAt.Valid && !a.User.PausedAt.Valid {
			return true
		}
	}
	return false
}
