package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// haltedCount cuenta los agentes parados que se pueden reanudar desde la lista.
func haltedCount(rows []vbase.AgentRow) int {
	n := 0
	for _, a := range rows {
		if a.Href != "" && a.User.HaltedAt.Valid {
			n++
		}
	}
	return n
}

// anyHaltable dice si queda alguno que parar.
func anyHaltable(rows []vbase.AgentRow) bool {
	for _, a := range rows {
		if a.Href != "" && !a.User.DisabledAt.Valid && !a.User.HaltedAt.Valid {
			return true
		}
	}
	return false
}
