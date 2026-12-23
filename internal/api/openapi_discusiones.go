package api

import "jighub/internal/authz"

// Documentación OpenAPI de los votos de discusión (discusiones.go). Va en su propio archivo y se registra en la tabla `docs` y en las
// etiquetas al arrancar, como la de los tableros, para no tocar el archivo común.

const tDiscs = "Discusiones"

func init() {
	// La etiqueta va antes de «Referencia», que cierra la lista.
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tDiscs, "Las discusiones de un proyecto: leerlas, abrirlas, responder y votar. Solo votan personas."}, last)
	for k, v := range map[string]opDoc{
		"GET " + projectGroup + "/discussions": {Tag: tDiscs, Summary: "Listar las discusiones", Public: true, Perm: authz.ProjectRead, Resp: discussionJSON{}, List: true,
			Query: []Param{{Name: "category", In: "query", Type: "string", Desc: "Solo una categoría (su slug)."},
				{Name: "state", In: "query", Type: "string", Desc: "Solo abiertas o cerradas.", Enum: []string{"abierta", "cerrada"}},
				{Name: "state_reason", In: "query", Type: "string", Desc: "Solo las cerradas con ese motivo.", Enum: []string{"resolved", "outdated", "duplicate"}},
				{Name: "q", In: "query", Type: "string", Desc: "Texto en el título."},
				{Name: "label", In: "query", Type: "string", Desc: "Solo las que llevan esa etiqueta del proyecto, por su nombre."}},
			Desc: "Las fijadas primero y luego por actividad, hasta 500. Con las discusiones apagadas, 404. Las ocultas solo salen para quien mantiene."},
		"PUT " + projectGroup + "/discussions/{number}/labels/{label}": {Tag: tDiscs, Summary: "Poner una etiqueta a una discusión", Perm: authz.ProjectLand, NoContent: true,
			Desc: "`{label}` es el nombre de una etiqueta del proyecto. El permiso es el de etiquetar issues. Es idempotente. Una oculta, para quien no modera, responde 404."},
		"DELETE " + projectGroup + "/discussions/{number}/labels/{label}": {Tag: tDiscs, Summary: "Quitar una etiqueta de una discusión", Perm: authz.ProjectLand, NoContent: true},
		"GET " + projectGroup + "/discussion-categories": {Tag: tDiscs, Summary: "Categorías de las discusiones", Public: true, Perm: authz.ProjectRead, Resp: categoryJSON{}, List: true,
			Desc: "Las categorías sin archivar: su `slug` es el que pide abrir una discusión."},
		"GET " + projectGroup + "/discussions/{number}": {Tag: tDiscs, Summary: "Leer una discusión", Public: true, Perm: authz.ProjectRead, Resp: discussionJSON{},
			Desc: "La descripción y una página del hilo (`limit`, `cursor`; `thread_next_cursor` es la siguiente)."},
		"POST " + projectGroup + "/discussions": {Tag: tDiscs, Summary: "Abrir una discusión", Perm: authz.ProjectComment, Body: discussionIn{}, Resp: discussionJSON{}, Status: 201,
			Desc: "`category`, `title` y `body`; `poll_options` en la categoría de encuestas. Pasa por las mismas puertas que la web: bloqueos, interruptor, límites y cupo diario (las de tus agentes cuentan contigo). Los anuncios los abre quien mantiene."},
		"POST " + projectGroup + "/discussions/{number}/comments": {Tag: tDiscs, Summary: "Responder en una discusión", Perm: authz.ProjectComment, Body: discussionCommentIn{}, Resp: commentJSON{}, Status: 201,
			Desc: "`body` y, para responder en un hilo, `thread_id`. Una discusión bloqueada responde 403 `locked`."},
		"POST " + projectGroup + "/discussions/{number}/vote": {Tag: tDiscs, Summary: "Votar a favor de una discusión", Perm: authz.ProjectComment, Resp: voteOut{},
			Desc: "Pone el voto a favor de quien llama en la discusión `{number}`. Es idempotente: repetirlo no suma (`changed` dice si algo cambió) y `votes` es el total. **Solo votan personas**: un agente recibe 403 `forbidden` (vota la persona que lo dirige). Pasa por la misma puerta que comentar: un bloqueo del proyecto, el interruptor general o un límite de interacción responden 403 con su código (`blocked_in_project`, `participation_closed`, `interaction_limited`); una discusión bloqueada, 403 `locked`. Sin discusiones activadas, o si la discusión está oculta y quien llama no modera, 404. Votar no avisa al autor."},
		"DELETE " + projectGroup + "/discussions/{number}/vote": {Tag: tDiscs, Summary: "Quitar el voto de una discusión", Perm: authz.ProjectComment, Resp: voteOut{},
			Desc: "Quita solo el voto de quien llama. Quitar uno que no estaba no falla: `changed` es `false`. Quitar el propio no pasa por los límites ni por el bloqueo de la discusión, como en la web; un agente recibe 403."},
		"PATCH " + projectGroup + "/discussions/{number}": {Tag: tDiscs, Summary: "Cerrar, reabrir o marcar la respuesta", Perm: authz.ProjectComment, Body: discussionPatch{}, Resp: discussionJSON{},
			Desc: "`state` (abierta o cerrada) y `answer_comment_id` (solo en preguntas; vacío la quita). Quien la abrió o quien modera. Al cerrar, `state_reason` (resolved, outdated o duplicate) es opcional; duplicate pide `duplicate_of`, el número de otra discusión del proyecto que puedas ver. Cerrar una ya cerrada no cambia su motivo y reabrir lo quita. Quien no modera no reabre una bloqueada ni una que cerró otra persona (403 `locked`)."},
	} {
		docs[k] = v
	}
}
