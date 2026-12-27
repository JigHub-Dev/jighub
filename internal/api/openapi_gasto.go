package api

import "jighub/internal/authz"

const tTokenUsage = "Gasto de tokens"

func init() {
	tagDescs = append(tagDescs, struct{ Tag, Desc string }{tTokenUsage, "Cuántos tokens gastaron los agentes en un proyecto. Lo manda cada persona o su agente, es voluntario y lo enviado se borra. Solo cifras, sin costes en dinero."})
	for k, v := range map[string]opDoc{
		"GET /api/v1/projects/{org}/{project}/token-usage": {Tag: tTokenUsage, Summary: "Ver el gasto de tokens", Perm: authz.ProjectRead, Public: true, Resp: usageViewJSON{},
			Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Cuántos días, contando hoy (1 a 366; por omisión 30)."},
				{Name: "change", In: "query", Type: "integer", Desc: "Solo lo anotado para ese @N, sin periodo."},
				{Name: "format", In: "query", Type: "string", Desc: "csv: cuánto rindió el periodo, en CSV. Solo miembros."}},
			Desc: "El total y las líneas por quien lo envió (persona o agente) y modelo. Las líneas son de los miembros del proyecto: a quien no lo es le llega `data` vacío, con el total del periodo, y con `change` el total a cero. A los miembros, sin `change`, les llega además `yield`: lo declarado cruzado con los cambios que entraron en principal y los revertidos, en total, por modelo y por quien lo envió, con lo que no tiene @N aparte; y `standing`: por agente, en los últimos 90 días, lo que declaró y cuántos de sus cambios seguían en pie a los 7 y a los 30 días, sin nota ni clasificación."},
		"POST /api/v1/projects/{org}/{project}/token-usage": {Tag: tTokenUsage, Summary: "Anotar gasto de tokens", Perm: authz.ProjectLand, Body: usageIn{}, Resp: usageAcceptedJSON{},
			Desc: "De 1 a 500 entradas. Quién envía sale del token. Repetir una `key` reemplaza sus cifras. `key`, `model` y `task` solo admiten A-Z a-z 0-9 . _ : / - (`task` sin /)."},
		"DELETE /api/v1/projects/{org}/{project}/token-usage": {Tag: tTokenUsage, Summary: "Borrar el gasto que enviaste", Perm: authz.ProjectComment, Resp: usageDeletedJSON{},
			Query: []Param{{Name: "key", In: "query", Type: "string", Desc: "Solo esa clave; sin ella, todo lo tuyo en el proyecto."}},
			Desc:  "Borra lo que envió tu cuenta y lo que enviaron tus agentes."},
	} {
		docs[k] = v
	}
}
