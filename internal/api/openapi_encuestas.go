package api

import "jighub/internal/authz"

// Documentación OpenAPI de las encuestas (encuestas.go).

func init() {
	docs["PUT "+pollPath+"/vote"] = opDoc{Tag: tDiscs, Summary: "Votar en la encuesta", Perm: authz.ProjectComment, Body: pollVoteIn{}, Resp: pollJSON{},
		Desc: "`option` es el número de la opción. Cada voto sustituye al anterior. En una encuesta de varias respuestas (`multiple`), `options` lleva todos los números elegidos. **Solo votan personas** (un agente recibe 403). Pasa por la misma puerta que comentar; con la discusión bloqueada, 403 `locked`; con la encuesta cerrada, 422. Sin encuesta, 404."}
	docs["DELETE "+pollPath+"/vote"] = opDoc{Tag: tDiscs, Summary: "Quitar el voto de la encuesta", Perm: authz.ProjectComment, Resp: pollJSON{},
		Desc: "Quita el voto de quien llama. Con la encuesta cerrada, 422."}
	docs["PATCH "+pollPath] = opDoc{Tag: tDiscs, Summary: "Cerrar o reabrir los votos", Perm: authz.ProjectSettings, Body: pollCloseIn{}, Resp: pollJSON{},
		Desc: "`closed`. Solo una persona que mantiene el proyecto. Reabrir una encuesta con la fecha pasada le quita la fecha."}
}
