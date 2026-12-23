package web

import (
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels["board.write"] = "Cambió un tablero"
	vbase.AuditLabels["board.published"] = "Hizo público un tablero"
	vbase.AuditLabels["board.trash.purge"] = "Eliminó para siempre algo de la papelera de un tablero"
}
