package web

func init() {
	auditLabels["board.write"] = "Cambió un tablero"
	auditLabels["board.published"] = "Hizo público un tablero"
	auditLabels["board.trash.purge"] = "Eliminó para siempre algo de la papelera de un tablero"
}
