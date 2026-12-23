package mcpsrv

// Lo que piden las herramientas de la foto, para la tabla de permisos_test.go.
func init() {
	h := herramientas["react_release"]
	h.args = []map[string]any{{"content_base64": "aGk="}}
	h.escribe = []string{"PUT /api/v1/user/avatar"}
	herramientas["set_profile_photo"] = h

	h.args = []map[string]any{{}}
	h.escribe = []string{"DELETE /api/v1/user/avatar"}
	herramientas["remove_profile_photo"] = h
}
