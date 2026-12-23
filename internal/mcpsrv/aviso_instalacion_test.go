package mcpsrv

// Lo que piden las herramientas del aviso de la instalación, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["instance_limits"]
	lee.args = []map[string]any{{}}
	lee.escribe = nil
	herramientas["instance_announcement"] = lee
	pone := herramientas["set_instance_limit"]
	pone.args = []map[string]any{{"text": "hola", "hours": 2}, {}}
	pone.escribe = []string{"PUT /api/v1/instance/announcement", "DELETE /api/v1/instance/announcement"}
	herramientas["set_instance_announcement"] = pone
}
