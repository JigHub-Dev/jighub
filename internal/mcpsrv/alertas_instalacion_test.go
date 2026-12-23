package mcpsrv

// Lo que piden las herramientas de los avisos de la instalación, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["instance_limits"]
	lee.args = []map[string]any{{}}
	lee.escribe = nil
	herramientas["instance_alerts"] = lee
	pone := herramientas["set_instance_limit"]
	pone.args = []map[string]any{{"check": "disco", "email": false, "mute_hours": 2}, {"check": "disco", "reset": true}}
	pone.escribe = []string{"PUT /api/v1/instance/alerts/disco", "DELETE /api/v1/instance/alerts/disco"}
	herramientas["set_instance_alert"] = pone
}
