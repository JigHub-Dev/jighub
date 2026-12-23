package mcpsrv

// Lo que piden las herramientas de bloqueos, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{}}
	herramientas["my_blocks"] = lee

	h := herramientas["react_release"]
	h.args = []map[string]any{{"user": "bot", "blocked": true}, {"user": "bot", "blocked": false}}
	h.escribe = []string{"PUT /api/v1/user/blocks/bot", "DELETE /api/v1/user/blocks/bot"}
	herramientas["set_block"] = h
}
