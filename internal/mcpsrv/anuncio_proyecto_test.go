package mcpsrv

// Lo que piden las herramientas del anuncio de proyecto, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["get_project"]
	herramientas["project_announcement"] = lee
	pone := herramientas["discussion_inactivity"]
	pone.args = []map[string]any{{"project": "a/b", "text": "hola"}, {"project": "a/b"}}
	pone.escribe = []string{"PUT /api/v1/projects/a/b/announcement", "DELETE /api/v1/projects/a/b/announcement"}
	herramientas["set_project_announcement"] = pone
}
