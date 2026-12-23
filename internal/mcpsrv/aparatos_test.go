package mcpsrv

// Lo que piden las herramientas de sesiones y aparatos, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{}}
	herramientas["my_sessions"] = lee

	h := herramientas["react_release"]
	h.args = []map[string]any{{"kind": "token", "id": "00000000-0000-0000-0000-000000000001"}}
	h.escribe = []string{"DELETE /api/v1/user/sessions/token/00000000-0000-0000-0000-000000000001"}
	herramientas["close_session"] = h

	h.args = []map[string]any{{}, {"account": "bot"}}
	h.escribe = []string{"POST /api/v1/user/sessions/close-all", "POST /api/v1/user/sessions/close-all"}
	herramientas["close_all_sessions"] = h
}
