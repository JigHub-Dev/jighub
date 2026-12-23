package api

import "jighub/internal/authz"

// Documentación OpenAPI del enjambre de una organización (enjambre_org.go).

func init() {
	docs["GET /api/v1/orgs/{org}/swarm"] = opDoc{Tag: tVivo, Summary: "Enjambre de una organización", Perm: authz.ProjectRead, Resp: orgSwarmJSON{},
		Desc: "Cómo va cada proyecto de la organización en una respuesta, lo que pide atención primero: tronco principal (`red`, `green`, `unverified` o `unknown` si no hay lectura reciente de jig), incidente abierto y quién lo lleva, agentes trabajando, parados y los que dicen estar atascados, la cola de agentes (tomadas, esperando, sin intentos, reparto pausado), lo que espera a una persona y los tokens declarados de hoy y de 7 días. Las tareas por aprobar (`tasks_to_approve`) y las aportaciones retenidas por moderación (`held_contributions`) solo se cuentan donde eres tú quien mantiene el proyecto, y nunca a un agente. Solo salen los proyectos de los que eres miembro (tampoco ser dueño de la organización añade otros); `others` cuenta los que ves y no son tuyos. El detalle de cada uno, en `…/projects/{org}/{project}/swarm`."}
}
