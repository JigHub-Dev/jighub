package api

import "jighub/internal/authz"

// Documentación OpenAPI de ordenar la cola en bloque (cola_orden.go).

func init() {
	docs["POST "+projectGroup+"/queue/order"] = opDoc{Tag: tIssues, Summary: "Ordenar varios issues de la cola de una vez", Perm: authz.ProjectLand, Body: queueOrderIn{}, Resp: queueOrderOut{},
		Desc: "Los de `numbers` (1 a 100), o todo lo que esté en la cola del `plan`, pasan delante de los demás de su prioridad, en ese orden; con " +
			"`priority` pasan antes todos a ella. No da por visto un texto cambiado ni devuelve intentos. Lo que no está en la cola va en `not_queued`. " +
			"Solo una persona."}
}
