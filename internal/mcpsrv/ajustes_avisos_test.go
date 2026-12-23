package mcpsrv

// Lo que piden las herramientas de ajustes de avisos, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{}}
	herramientas["notification_settings"] = lee

	h := herramientas["react_release"]
	h.args = []map[string]any{{"digest": "dia"}}
	h.escribe = []string{"PATCH /api/v1/user/notification-settings"}
	herramientas["set_notification_settings"] = h
}
