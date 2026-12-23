package api

import (
	"jighub/internal/authz"
	"jighub/internal/tasks"
)

// Documentación OpenAPI de las tareas en runners (tareas.go).
func init() {
	const members = "Solo miembros del proyecto, también en uno público; a los demás, 404."
	b := projectGroup + "/task-runs"
	docs["GET "+b] = opDoc{Tag: tVivo, Summary: "Ejecuciones de tareas", Perm: authz.ProjectRead, List: true, Resp: taskRunJSON{},
		Query: paged(Param{Name: "task", In: "query", Type: "string", Desc: "Solo las de esa tarea."},
			Param{Name: "state", In: "query", Type: "string", Desc: "Solo las que están así.", Enum: tasks.States},
			Param{Name: "by", In: "query", Type: "string", Desc: "Solo las que lanzó esa cuenta."},
			Param{Name: "tx", In: "query", Type: "integer", Desc: "Solo las de ese `@N`."},
			Param{Name: "trigger", In: "query", Type: "string", Desc: "Solo las que salieron así; `auto`, cualquiera que saliera sola.", Enum: tasks.TriggerFilters}),
		Desc: "Las últimas 100 que cumplen los filtros, las más nuevas primero. " + members}
	docs["GET "+b+"/{id}"] = opDoc{Tag: tVivo, Summary: "Una ejecución de una tarea", Perm: authz.ProjectRead, Resp: taskRunDetailJSON{},
		Desc: "Su estado, el final del registro y sus archivos. " + members}
	docs["DELETE "+b+"/{id}"] = opDoc{Tag: tVivo, Summary: "Borrar una ejecución terminada", Perm: authz.ProjectSettings, NoContent: true,
		Query: []Param{{Name: "confirm", In: "query", Type: "boolean", Desc: "Tiene que ser `true`: sin él no borra."}},
		Desc:  "Con su registro y sus archivos, para siempre: solo una persona que administra el proyecto (a un agente, 403 `people_only`). Sin `confirm=true`, 409 `confirmation_required`. Una en marcha se cancela antes (422). " + members}
	docs["GET "+b+"/{id}/log"] = opDoc{Tag: tVivo, Summary: "El registro entero de una ejecución", Perm: authz.ProjectRead, Download: "text/plain",
		Desc: "Con los secretos tapados. " + members}
	docs["GET "+b+"/{id}/files/{file}"] = opDoc{Tag: tVivo, Summary: "Bajar un archivo de una ejecución", Perm: authz.ProjectRead, Download: "application/octet-stream",
		Desc: "Contenido ajeno: siempre como descarga. " + members}
	docs["GET "+projectGroup+"/tasks"] = opDoc{Tag: tVivo, Summary: "Las tareas del proyecto", Public: true, Perm: authz.ProjectRead, Resp: taskListJSON{},
		Desc: "Las que declara `jig.toml` en la punta, si quien administra las aceptó y si este token puede lanzarlas."}
	const rules = " Solo tareas sin secretos cuya definición de ahora aceptó quien administra el proyecto (en la web); las demás, 403. Un agente parado o fuera de su horario recibe `cannot_land_now`."
	docs["POST "+projectGroup+"/tasks/{task}/run"] = opDoc{Tag: tVivo, Summary: "Lanzar una tarea", Perm: authz.ProjectLand, Body: taskRunIn{}, Resp: taskRunJSON{}, Status: 201,
		Desc: "Sobre la punta del tronco, con los parámetros que declara la tarea." + rules}
	docs["POST "+b+"/{id}/repeat"] = opDoc{Tag: tVivo, Summary: "Repetir una ejecución", Perm: authz.ProjectLand, Resp: taskRunJSON{}, Status: 201,
		Desc: "Mismo `@N` y parámetros. Si la definición cambió en la punta desde entonces, 403." + rules}
	docs["POST "+b+"/{id}/cancel"] = opDoc{Tag: tVivo, Summary: "Cancelar una ejecución", Perm: authz.ProjectLand, Resp: taskRunJSON{},
		Desc: "Con un token, solo las que lanzó la misma cuenta. Las de otros las cancela en la web quien administra."}
}
