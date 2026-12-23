package mcpsrv

// Lo que pide la herramienta de frenar agentes, para la tabla de permisos_test.go.
func init() {
	lee := herramientas["list_collections"]
	lee.args = []map[string]any{{}, {"org": "a"}}
	herramientas["my_agents"] = lee

	h := herramientas["react_release"]
	h.args = []map[string]any{{"agent": "bot"}}
	h.escribe = []string{"POST /api/v1/agents/bot/pause"}
	herramientas["pause_agent"] = h

	c := herramientas["react_release"]
	c.args = []map[string]any{{"agent": "bot"}}
	c.escribe = []string{"POST /api/v1/agents/bot/revoke-credentials"}
	herramientas["cut_agent_credentials"] = c

	all := herramientas["react_release"]
	all.args = []map[string]any{{}}
	all.escribe = []string{"POST /api/v1/user/agents/pause"}
	herramientas["pause_all_agents"] = all
}
