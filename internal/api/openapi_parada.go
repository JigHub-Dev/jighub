package api

import "jighub/internal/authz"

// Documentación OpenAPI de parar el enjambre (parada.go).
func init() {
	const what = " Parado, un agente lee y pregunta, pero no toma de la cola, no entra cambios, no propone ni lanza: esas rutas " +
		"le contestan 403 (`agent_stopped` o `cannot_land_now`) con el motivo. Reanudar solo lo hace una persona en la web."
	docs["POST "+projectGroup+"/swarm/halt"] = opDoc{Tag: tVivo, Summary: "Parar el enjambre de un proyecto", Perm: authz.ProjectSettings,
		Body: haltIn{}, Resp: swarmHaltJSON{}, Desc: "Para a todos los agentes en este proyecto. Un agente no puede pedirlo." + what}
	docs["POST /api/v1/agents/{handle}/halt"] = opDoc{Tag: tCuenta, Summary: "Parar a un agente", Perm: authz.AccountSessions,
		Body: haltIn{}, Resp: agentHaltJSON{},
		Desc: "Para a un solo agente en todos sus proyectos. Lo pide quien puede frenarlo (la persona que responde por él); un agente no, " +
			"tampoco para sí. 409 si ya estaba parado; lo ajeno contesta 404 igual que lo que no existe." + what}
	docs["POST "+agentsHaltRoute] = opDoc{Tag: tCuenta, Summary: "Parar a todos tus agentes", Perm: authz.AccountSessions,
		Body: haltIn{}, Resp: agentHaltAllJSON{},
		Desc: "Para a los agentes por los que respondes, en todos los proyectos, y contesta los que paró ahora. Un agente no puede pedirlo." + what}
}
