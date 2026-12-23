package api

import "jighub/internal/authz"

// Documentación OpenAPI de cambiar varios issues a la vez (issues_lote.go).

func init() {
	docs["POST "+projectGroup+"/issues/bulk"] = opDoc{Tag: tIssues, Summary: "Cambiar varios issues a la vez", Perm: authz.ProjectLand, Body: issueBulkIn{}, Resp: issueBulkOut{},
		Desc: "Un mismo cambio en hasta 100 issues: los de `numbers` o, con `plan` (el número de un issue), lo que cuelga de él en este proyecto: " +
			"`close`, `assign` y demás van a lo abierto, `reopen` a lo cerrado, `label`, `unlabel` y `milestone` a todo, `queue` a lo abierto sin " +
			"sub-issues abiertos (sin `value`, lo que ya está en la cola conserva su prioridad) y `dequeue` a todo y al propio issue; con `plan` " +
			"no valen `parent` ni `transfer`. `action` es `close` (`value`: `resolved` por defecto o `not_planned`), `reopen`, " +
			"`label` y `unlabel` (nombre de la etiqueta), `assign` y `unassign` (handle de persona o agente), `milestone` (título; vacío lo quita), " +
			"`status` (`todo`, `doing` o `review`), `parent` y `blocked_by` (número del otro issue), `queue` (meterlos en la cola de agentes; `value`: " +
			"`alta`, `normal` por defecto o `baja`; solo una persona, 403 a un agente; uno ya encolado cuyo texto cambió o que agotó sus intentos falla " +
			"y se revisa en su ficha), `dequeue` (sacarlos de la cola; solo una persona) o `transfer` (proyecto de destino, de la misma " +
			"organización; pide `project.land` también allí, y si es público lo movido lo será). Cada issue se cambia por separado: la respuesta " +
			"dice cuáles cambiaron (`done`), cuáles ya estaban así (`skipped`) y cuáles fallaron (`failed`, con su código y motivo); " +
			"al mover, `moved` dice el número nuevo de cada uno. Con `dry_run` hace las mismas comprobaciones y no escribe nada: `done` son los que " +
			"cambiarían y, al mover, `transfers` dice cuántos comentarios viajarían y qué etiquetas e hito se perderían (el número nuevo no se " +
			"sabe aún). No simula `parent`, `blocked_by`, `queue` ni `dequeue` (422) ni mira los topes de escritura."}
}
