package mcpsrv

// Lo que piden las herramientas del perfil, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{}}
	herramientas["my_profile"] = lee

	h := herramientas["react_release"]
	h.args = []map[string]any{{"bio": "x"}}
	h.escribe = []string{"PATCH /api/v1/user/profile"}
	herramientas["edit_profile"] = h

	h.args = []map[string]any{{"action": "create", "name": "n"}, {"action": "edit", "slug": "x", "name": "m"}, {"action": "delete", "slug": "x"}}
	h.escribe = []string{"POST /api/v1/user/lists", "PATCH /api/v1/user/lists/x", "DELETE /api/v1/user/lists/x"}
	herramientas["manage_profile_list"] = h
}
