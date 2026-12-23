package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de los incidentes (incidentes.go).

func init() {
	b := projectGroup + "/incidents"
	trunk := Param{Name: "trunk", In: "query", Type: "string", Desc: "El tronco del incidente; sin él, principal."}
	for k, v := range map[string]opDoc{
		"GET " + b: {Tag: tVivo, Summary: "Incidentes del verificador", Public: true, Perm: authz.ProjectRead, List: true, Resp: incidentItemJSON{}, Query: append(paged(), pReadTrunk),
			Desc: "El abierto y los anteriores que jig conserva, del más reciente al más antiguo, con su dueño. `notes` solo para miembros del proyecto. Con `trunk` distinto de principal llegan los de ese tronco, con su propio dueño, sus notas y su issue."},
		"GET " + b + "/{id}": {Tag: tVivo, Summary: "Un incidente", Public: true, Perm: authz.ProjectRead, Resp: incidentDetailJSON{},
			Query: []Param{pReadTrunk, {Name: "notes_page", In: "query", Type: "integer", Desc: "Página de notas, desde 1 (50 por página)."}},
			Desc:  "Con el resumen del verificador y las notas de postmortem (`note_list`, solo para miembros). Si jig ya no lo guarda pero tiene notas, llega con `gone: true`."},
		"POST " + b + "/{id}/claim": {Tag: tVivo, Summary: "Tomar un incidente", Perm: authz.ProjectLand, Resp: incidentClaimJSON{},
			Query: []Param{trunk, {Name: "agent", In: "query", Type: "string", Desc: "Tu nombre en jig: distingue a quienes trabajan con la misma cuenta."}},
			Desc:  "Quien llama queda como dueño del incidente abierto. Repetirlo quien lo tiene lo renueva, igual que escribir una nota. 409 `conflict` si ya está cerrado o lo tiene otro que ha dado señales hace menos de 45 minutos; pasado ese plazo (`stale`), lo releva y `relieved_from` dice a quién."},
		"DELETE " + b + "/{id}/claim": {Tag: tVivo, Summary: "Soltar un incidente", Perm: authz.ProjectLand, NoContent: true, Query: []Param{trunk},
			Desc: "El propio o, una persona que gestione el proyecto, el de otro. 404 si no lo tiene nadie."},
		"POST " + b + "/{id}/notes": {Tag: tVivo, Summary: "Escribir una nota de postmortem", Perm: authz.ProjectLand, Body: textIn{}, Resp: incidentNoteJSON{}, Status: 201,
			Query: []Param{trunk, {Name: "agent", In: "query", Type: "string", Desc: "Tu nombre en jig: firma con él lo que pase a las notas del proyecto."}},
			Desc:  "`body` en Markdown de hasta 20 000 caracteres. No se editan: una corrección va en otra nota. La propia la borra quien la escribió, si es una persona. Con el incidente cerrado, la primera nota de un miembro queda además, en una línea recortada y con la caducidad de siempre, en las notas para agentes del proyecto (`in_project_notes`)."},
		"DELETE " + b + "/{id}/notes/{note}": {Tag: tVivo, Summary: "Borrar una nota de postmortem propia", Perm: authz.ProjectLand, NoContent: true, Query: []Param{trunk},
			Desc: "Solo la persona que la escribió: no tiene vuelta, y un agente recibe 403. `note` es el `id` de `note_list`; con `trunk`, la de ese tronco de versión. 404 si no hay una tuya con ese número."},
		"POST " + b + "/{id}/queue": {Tag: tVivo, Summary: "Mandar un incidente a la cola de agentes", Perm: authz.ProjectLand, Resp: incidentQueuedJSON{}, Query: []Param{trunk},
			Desc: "Solo una persona que pueda ordenar la cola. Abre un issue del incidente abierto y lo pone en la cola con prioridad alta; si ya se mandó, devuelve el mismo (`created: false`). El issue se cierra solo cuando el tronco vuelve a verde. Con `trunk`, el de ese tronco de versión (422 si no es un tronco de versión abierto). 409 `conflict` si el incidente ya no está abierto o la cola está llena."},
		"PUT " + b + "/auto-queue": {Tag: tVivo, Summary: "Mandar solos a la cola los incidentes", Perm: authz.ProjectLand, Body: incidentAutoJSON{}, Resp: incidentAutoJSON{},
			Desc: "Apagado por omisión. Solo una persona con `project.land` y `project.settings`. Encendido, cada incidente que se abra, en principal o en un tronco de versión, entra en la cola a su nombre, mientras siga pudiendo ordenarla."},
	} {
		docs[k] = v
	}
}
