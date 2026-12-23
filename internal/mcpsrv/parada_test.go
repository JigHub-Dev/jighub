package mcpsrv

// Lo que pide la herramienta de parar, para la tabla de permisos_test.go.
func init() {
	h := herramientas["react_release"]
	h.args = []map[string]any{{"project": "a/b", "reason": "en bucle"}, {}, {"agent": "@bot"}}
	h.escribe = []string{"POST /api/v1/projects/a/b/swarm/halt", "POST /api/v1/user/agents/halt", "POST /api/v1/agents/bot/halt"}
	herramientas["halt_agents"] = h
}
