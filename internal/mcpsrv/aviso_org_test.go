package mcpsrv

// Lo que piden las herramientas del aviso de organización, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{"org": "a"}}
	herramientas["org_announcement"] = lee
	pone := herramientas["set_org_discussions_project"]
	pone.args = []map[string]any{{"org": "a", "text": "hola"}, {"org": "a"}}
	pone.escribe = []string{"PUT /api/v1/orgs/a/announcement", "DELETE /api/v1/orgs/a/announcement"}
	herramientas["set_org_announcement"] = pone
}
