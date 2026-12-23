package mcpsrv

// Lo que pide org_page, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{"org": "a"}}
	herramientas["org_page"] = lee

	w := herramientas["react_release"]
	w.args = []map[string]any{{"org": "a", "listed": true}}
	w.escribe = []string{"PUT /api/v1/orgs/a/membership"}
	herramientas["set_org_listing"] = w
}
