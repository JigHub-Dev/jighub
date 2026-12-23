package mcpsrv

// Lo que pide org_pulse, para la tabla de permisos_test.go.
func init() {
	p := herramientas["project_pulse"]
	p.args = []map[string]any{{"org": "a"}, {"org": "a", "days": 30}, {"org": "a", "since": "2026-12-01", "until": "2026-12-15"}}
	p.escribe = nil
	herramientas["org_pulse"] = p
}
