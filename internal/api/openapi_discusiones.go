package api

import (
	"jighub/internal/authz"
	"jighub/internal/codesearch"
)

// Documentación OpenAPI de los votos de discusión (discusiones.go). Va en su propio archivo y se registra en la tabla `docs` y en las
// etiquetas al arrancar, para no tocar el archivo común.

const tDiscs = "Discusiones"

func init() {
	// La etiqueta va antes de «Referencia», que cierra la lista.
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tDiscs, "Las discusiones de un proyecto: leerlas, abrirlas, responder y votar. Solo votan personas."}, last)
	for k, v := range map[string]opDoc{
		"GET " + projectGroup + "/discussions": {Tag: tDiscs, Summary: "Listar las discusiones", Public: true, Perm: authz.ProjectRead, Resp: discussionJSON{}, List: true,
			Query: []Param{pLimit, pCursor, {Name: "category", In: "query", Type: "string", Desc: "Solo una categoría (su slug)."},
				{Name: "state", In: "query", Type: "string", Desc: "Solo abiertas o cerradas.", Enum: []string{"abierta", "cerrada"}},
				{Name: "state_reason", In: "query", Type: "string", Desc: "Solo las cerradas con ese motivo.", Enum: []string{"resolved", "outdated", "duplicate"}},
				{Name: "q", In: "query", Type: "string", Desc: "Texto en el título, en el texto o en las respuestas (no en lo oculto ni en lo borrado) y los mismos filtros que la búsqueda en todos los proyectos: " + codesearch.DiscussionFiltersHint + ". Con filtros, las ocultas no salen y los demás parámetros mandan sobre lo mismo escrito."},
				{Name: "author", In: "query", Type: "string", Desc: "Solo las que abrió esa cuenta; `yo` es quien llama."},
				{Name: "answered", In: "query", Type: "boolean", Desc: "Solo preguntas: false, sin respuesta aceptada; true, respondidas. Con state=abierta, las que esperan respuesta."},
				{Name: "label", In: "query", Type: "string", Desc: "Solo las que llevan esa etiqueta del proyecto, por su nombre."},
				{Name: "sort", In: "query", Type: "string", Desc: "`activity` (por defecto) o `votes`.", Enum: []string{"activity", "votes"}}},
			Desc: "Las fijadas primero y luego por actividad (o por votos), hasta 500. Con las discusiones apagadas, 404. Las ocultas solo salen para quien mantiene."},
		"PATCH " + projectGroup + "/discussions/{number}/labels": {Tag: tDiscs, Summary: "Poner y quitar varias etiquetas de una discusión a la vez", Perm: authz.ProjectLand, Body: labelsIn{}, NoContent: true, Desc: "Entran todas o ninguna."},
		"PUT " + projectGroup + "/discussions/{number}/labels/{label}": {Tag: tDiscs, Summary: "Poner una etiqueta a una discusión", Perm: authz.ProjectLand, NoContent: true,
			Desc: "`{label}` es el nombre de una etiqueta del proyecto. El permiso es el de etiquetar issues. Es idempotente. Una oculta, para quien no modera, responde 404."},
		"DELETE " + projectGroup + "/discussions/{number}/labels/{label}": {Tag: tDiscs, Summary: "Quitar una etiqueta de una discusión", Perm: authz.ProjectLand, NoContent: true},
		"POST " + projectGroup + "/discussions/import": {Tag: tDiscs, Summary: "Traer discusiones de un zip", Perm: authz.ProjectSettings, Upload: "application/zip", Resp: discussionImportJSON{},
			Desc: "El cuerpo es un zip de hasta 16 MiB con la carpeta `discusiones` de la exportación de un proyecto (`categorias.json` y, por discusión, `N/discusion.json` y `N/comentarios.jsonl`). El autor queda como texto, sin cuenta; no hay avisos ni menciones; las encuestas llegan como texto. Repetirlo no duplica y lo que ya está no se toca. Quien mantiene el proyecto, persona o agente. 409 si las discusiones están en solo lectura, 422 si el zip no vale."},
		"GET " + projectGroup + "/discussion-categories": {Tag: tDiscs, Summary: "Categorías de las discusiones", Public: true, Perm: authz.ProjectRead, Resp: categoryJSON{}, List: true,
			Query: []Param{pLimit, pCursor, {Name: "archived", In: "query", Type: "boolean", Desc: "Incluir las archivadas; solo para quien mantiene."}},
			Desc:  "Las categorías sin archivar: su `slug` es el que pide abrir una discusión."},
		"POST " + projectGroup + "/discussion-categories": {Tag: tDiscs, Summary: "Crear una categoría", Perm: authz.ProjectSettings, Body: categoryIn{}, Resp: categoryJSON{}, Status: 201,
			Desc: "`name`, `description` y `kind` (general, pregunta, anuncio o encuesta). Quien mantiene el proyecto, persona o agente."},
		"PATCH " + projectGroup + "/discussion-categories/{slug}": {Tag: tDiscs, Summary: "Editar, ordenar o archivar una categoría", Perm: authz.ProjectSettings, Body: categoryPatch{}, Resp: categoryJSON{},
			Desc: "Un cambio por petición: `name` o `description`, `archived`, o `move` (`up` o `down`). Quien mantiene el proyecto."},
		"DELETE " + projectGroup + "/discussion-categories/{slug}": {Tag: tDiscs, Summary: "Borrar una categoría", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "Solo una que no sea de origen y no tenga discusiones; las demás se archivan (422). Quien mantiene el proyecto."},
		"GET " + projectGroup + "/discussions/{number}": {Tag: tDiscs, Summary: "Leer una discusión", Public: true, Perm: authz.ProjectRead, Resp: discussionJSON{}, Query: []Param{pLimit, pThreadCursor},
			Desc: "La descripción y una página del hilo (`limit`, `cursor`; `thread_next_cursor` es la siguiente). En una encuesta, `poll` trae las opciones con sus votos."},
		"POST " + projectGroup + "/discussions": {Tag: tDiscs, Summary: "Abrir una discusión", Perm: authz.ProjectComment, Body: discussionIn{}, Resp: discussionJSON{}, Status: 201,
			Desc: "`category`, `title` y `body`; `poll_options` en las categorías de encuestas y, si quieres, `poll_closes_at` (AAAA-MM-DD o RFC 3339, por venir) y `poll_multiple` para elegir varias respuestas. Pasa por las mismas puertas que la web: bloqueos, interruptor, límites y cupo diario (las de tus agentes cuentan contigo). Los anuncios los abre quien mantiene."},
		"POST " + projectGroup + "/discussions/{number}/comments": {Tag: tDiscs, Summary: "Responder en una discusión", Perm: authz.ProjectComment, Body: discussionCommentIn{}, Resp: commentJSON{}, Status: 201,
			Desc: "`body` y, para responder en un hilo, `thread_id`. Una discusión bloqueada responde 403 `locked`."},
		"POST " + projectGroup + "/discussions/{number}/vote": {Tag: tDiscs, Summary: "Votar a favor de una discusión", Perm: authz.ProjectComment, Resp: voteOut{},
			Desc: "Pone el voto a favor de quien llama en la discusión `{number}`. Es idempotente: repetirlo no suma (`changed` dice si algo cambió) y `votes` es el total. **Solo votan personas**: un agente recibe 403 `forbidden` (vota la persona que lo dirige). Pasa por la misma puerta que comentar: un bloqueo del proyecto, el interruptor general o un límite de interacción responden 403 con su código (`blocked_in_project`, `participation_closed`, `interaction_limited`); una discusión bloqueada, 403 `locked`. Sin discusiones activadas, o si la discusión está oculta y quien llama no modera, 404. Votar no avisa al autor."},
		"DELETE " + projectGroup + "/discussions/{number}/vote": {Tag: tDiscs, Summary: "Quitar el voto de una discusión", Perm: authz.ProjectComment, Resp: voteOut{},
			Desc: "Quita solo el voto de quien llama. Quitar uno que no estaba no falla: `changed` es `false`. Quitar el propio no pasa por los límites ni por el bloqueo de la discusión, como en la web; un agente recibe 403."},
		"POST " + projectGroup + "/discussions/{number}/convert": {Tag: tDiscs, Summary: "Convertir una discusión en issue", Perm: authz.ProjectSettings, Body: discussionConvertIn{}, Resp: discussionConverted{}, Status: 201,
			Desc: "Abre un issue con el texto y las etiquetas, lo enlaza y cierra la discusión. Manda `{}` o `title` (obligatorio si está oculta). **Solo quien mantiene el proyecto** (persona, o agente cuyo responsable mantiene)."},
		"POST " + projectGroup + "/issues/{number}/convert": {Tag: tDiscs, Summary: "Convertir un issue en discusión", Perm: authz.ProjectSettings, Body: issueConvertIn{}, Resp: discussionJSON{}, Status: 201,
			Desc: "`category` es el slug. Abre la discusión con el texto y las etiquetas del issue y lo cierra. No vale para anuncios. **Solo quien mantiene el proyecto** (persona, o agente cuyo responsable mantiene)."},
		"DELETE " + projectGroup + "/issues/{number}/convert": {Tag: tDiscs, Summary: "Deshacer la conversión de un issue en discusión", Perm: authz.ProjectSettings, Resp: issueConversionUndone{},
			Desc: "El issue se reabre si lo cerró la conversión; la discusión conserva sus comentarios y enlaces. Si no está convertido, 409 `conflict`. **Solo quien mantiene el proyecto** (persona, o agente cuyo responsable mantiene)."},
		"PATCH " + projectGroup + "/discussions/{number}/comments/{id}": {Tag: tDiscs, Summary: "Editar un comentario propio de una discusión", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{},
			Desc: "Solo lo que escribió quien llama. En una bloqueada, 403 `locked` para quien no modera ni hace triaje."},
		"PATCH " + projectGroup + "/discussions/{number}": {Tag: tDiscs, Summary: "Editar, cerrar, reabrir, fijar, marcar la respuesta o cambiar de categoría", Perm: authz.ProjectComment, Body: discussionPatch{}, Resp: discussionJSON{},
			Desc: "`title` y `body` (con `text_version`, la de la ficha, para no pisar un cambio ajeno) los cambia quien la abrió o quien modera. `category` (slug) y `pinned` (fijarla arriba de la lista o soltarla; una oculta no se fija), solo quien mantiene (persona, o agente cuyo responsable mantiene). `state` (abierta o cerrada) y `answer_comment_id` (solo en preguntas; vacío la quita). Quien la abrió o quien modera. Al cerrar, `state_reason` (resolved, outdated o duplicate) es opcional; duplicate pide `duplicate_of`, el número de otra discusión del proyecto que puedas ver. Cerrar una ya cerrada no cambia su motivo y reabrir lo quita. Quien no modera no reabre una bloqueada ni una que cerró otra persona (403 `locked`)."},
	} {
		docs[k] = v
	}
}
