package api

import "jighub/internal/authz"

// Documentación OpenAPI de los frenos de un agente (agentes_control.go).
func init() {
	const who = " Lo pide el propio agente para sí, sin permiso, o la persona que responde por él (o mantiene la organización " +
		"responsable) con `account.sessions`. Un agente no frena a otro. Lo ajeno contesta 404."
	docs["POST /api/v1/agents/{handle}/pause"] = opDoc{Tag: tCuenta, Summary: "Poner en pausa a un agente", Perm: authz.AccountSessions,
		Body: agentPauseIn{}, Resp: agentPauseJSON{},
		Desc: "Desde ese momento el agente no puede nada; sus credenciales se conservan y vuelven a valer cuando una persona quita la pausa en la web." + who}
	docs["POST /api/v1/agents/{handle}/revoke-credentials"] = opDoc{Tag: tCuenta, Summary: "Cortar todas las credenciales de un agente",
		Perm: authz.AccountSessions, Resp: agentCutJSON{},
		Desc: "Revoca sus tokens, sesiones, autorizaciones de jig y de la terminal, runners y políticas de CI. No lo desactiva ni le quita " +
			"accesos, y no se deshace. Si lo pide el agente, la credencial de la petición deja de valer al contestar." + who}
	docs["POST "+agentsPauseRoute] = opDoc{Tag: tCuenta, Summary: "Poner en pausa a todos tus agentes", Perm: authz.AccountSessions,
		Body: agentPauseAllIn{}, Resp: agentPauseAllJSON{},
		Desc: "Sin `org`, los agentes por los que respondes; con `org`, los de esa organización que gestionas (404 si no hay ninguno). " +
			"Contesta los que se pausaron ahora. Un agente no puede pedirlo. Las pausas se quitan una a una, en la web."}
	docs["GET "+agentsRoute] = opDoc{Tag: tCuenta, Summary: "Tus agentes de un vistazo", Perm: authz.AccountSessions, Resp: agentListJSON{},
		Query: []Param{{Name: "org", In: "query", Type: "string", Desc: "Solo los de esa organización."}},
		Desc: "Una persona ve sus agentes y los de las organizaciones donde es dueña, con `account.sessions`; un agente, solo a sí mismo. " +
			"De cada uno: responsable, pausa, último uso, credenciales vigentes, a qué llega por un rol suyo y lo que tiene pendiente. " +
			"Lo de proyectos que no ves no sale."}
}
