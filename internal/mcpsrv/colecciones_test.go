package mcpsrv

// Lo que escribe manage_collection, para la tabla de permisos_test.go.
func init() {
	h := herramientas["react_release"]
	h.args = []map[string]any{{"action": "create", "org": "a", "title": "t"}, {"action": "edit", "slug": "x", "title": "u"}, {"action": "delete", "slug": "x"}}
	h.escribe = []string{"POST /api/v1/collections", "PATCH /api/v1/collections/x", "DELETE /api/v1/collections/x"}
	herramientas["manage_collection"] = h
}
