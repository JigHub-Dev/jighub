package mcpsrv

// Lo que pide org_rules, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{"org": "a"}}
	herramientas["org_rules"] = lee
}
