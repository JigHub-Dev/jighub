package api

import (
	"time"

	"jighub/internal/authz"
)

type boardFieldRenameIn struct {
	Name string `json:"name"`
}

type boardOptionIn struct {
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"` // seis cifras hexadecimales
	Description string `json:"description,omitempty"`
}

type boardOptionPatchIn struct {
	Name        *string `json:"name,omitempty"`
	Color       *string `json:"color,omitempty"`
	Description *string `json:"description,omitempty"`
	ClosesIssue *bool   `json:"closes_issue,omitempty"` // llegar a esta columna cierra el issue
}

type boardIterationsIn struct {
	Count int `json:"count,omitempty"` // de 1 a 26
}

type boardIterationsOut struct {
	Data []iterationJSON `json:"data"`
}

type boardIterationPatchIn struct {
	Title    *string `json:"title,omitempty"`
	StartsOn *string `json:"starts_on,omitempty"`
	Days     *int    `json:"days,omitempty"`
}

type boardRuleIn struct {
	Field  string `json:"field"`
	Option string `json:"option"`
}

type boardDraftPatchIn struct {
	Title *string `json:"title,omitempty"`
	Body  *string `json:"body,omitempty"`
}

type boardConvertIn struct {
	Project string `json:"project"`
}

type boardArchivedJSON struct {
	ID         string    `json:"id"`
	Project    string    `json:"project"`
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	ArchivedAt time.Time `json:"archived_at"`
}

var confirmValues = []Param{{Name: "confirm_values", In: "query", Type: "integer", Desc: "Cuántos valores de ítems se pierden; hace falta si hay alguno."}}

func init() {
	n := "/api/v1/orgs/{org}/boards/{number}"
	const lost = " Si algún ítem lo tiene puesto, sin `confirm_values` no borra (422 con el recuento en `error.details`) y si ya es otro responde 409. Lo que borra un agente queda en la papelera del tablero."
	for k, v := range map[string]opDoc{
		"PATCH " + n + "/fields/{field}":        {Summary: "Renombrar un campo", Body: boardFieldRenameIn{}, NoContent: true},
		"POST " + n + "/fields/{field}/options": {Summary: "Añadir una opción a un campo de selección", Body: boardOptionIn{}, Resp: fieldOptionJSON{}, Status: 201},
		"PATCH " + n + "/fields/{field}/options/{option}": {Summary: "Cambiar una opción", Body: boardOptionPatchIn{}, Resp: fieldOptionJSON{},
			Desc: "`closes_issue`: al llegar un ítem a esta columna se cierra su issue como resuelto, solo si quien lo mueve puede cerrarlo (`project.land`); si no, se mueve y sigue abierto. Las reglas y automatizaciones que ponen el valor no cierran nada."},
		"DELETE " + n + "/fields/{field}/options/{option}":       {Summary: "Borrar una opción", NoContent: true, Query: confirmValues, Desc: "Se va con las reglas que la usan." + lost},
		"POST " + n + "/fields/{field}/iterations":               {Summary: "Añadir iteraciones a continuación de la última", Body: boardIterationsIn{}, Resp: boardIterationsOut{}, Status: 201},
		"PATCH " + n + "/fields/{field}/iterations/{iteration}":  {Summary: "Cambiar una iteración", Body: boardIterationPatchIn{}, Resp: iterationJSON{}},
		"DELETE " + n + "/fields/{field}/iterations/{iteration}": {Summary: "Borrar una iteración", NoContent: true, Query: confirmValues, Desc: "Sus ítems quedan sin iteración." + lost},
		"POST " + n + "/fields/{field}/iterations/{iteration}/rollover": {Summary: "Pasar lo abierto a otra iteración", Body: boardRolloverIn{}, Resp: boardRolloverOut{},
			Desc: "Los ítems abiertos de `{iteration}` pasan a `to` (id o título; sin él, la siguiente por fecha). Lo cerrado, lo archivado y lo que no puedes ver se queda. Sin iteración posterior, 422."},
		"POST " + n + "/views":                {Summary: "Crear una vista del tablero", Body: boardMyViewIn{}, Resp: viewJSON{}, Status: 201, Desc: "La ven todos los que leen el tablero."},
		"PATCH " + n + "/views/{id}":          {Summary: "Cambiar una vista del tablero", Body: boardMyViewPatch{}, Resp: viewJSON{}, Desc: "Lo que no va se queda; el tipo no cambia."},
		"DELETE " + n + "/views/{id}":         {Summary: "Borrar una vista del tablero", NoContent: true, Desc: "Siempre queda al menos una (422). La que borra un agente queda en la papelera del tablero."},
		"GET " + n + "/removed":               {Summary: "Papelera del tablero", Resp: removedOut{}, Desc: "Lo que los agentes quitaron (tarjetas, campos, opciones, iteraciones y vistas), lo más reciente primero, hasta 500. Lo que borra una persona no pasa por aquí."},
		"POST " + n + "/removed/{id}/restore": {Summary: "Restaurar algo de la papelera", Resp: removedJSON{}, Desc: "Vuelve con sus identificadores y sus valores; lo puesto después no se pisa. 409 si ya hay otro igual o si aquello a lo que pertenecía ya no existe (restaura eso primero)."},
		"DELETE " + n + "/removed/{id}":       {Summary: "Eliminar para siempre algo de la papelera", NoContent: true, Desc: "Solo una persona: a un agente responde 403 `people_only`."},
		"PUT " + n + "/rules/{trigger}": {Summary: "Poner la regla de un evento", Body: boardRuleIn{}, NoContent: true,
			Desc: "`trigger`: `added`, `assigned`, `proposed` (se abre una propuesta con `fixes` del issue, de quien podría cerrarlo), `closed` o `reopened`. El campo de selección pasa a esa opción; no toca el issue."},
		"DELETE " + n + "/rules/{trigger}": {Summary: "Quitar la regla de un evento", NoContent: true},
		"PATCH " + n + "/items/{item}":     {Summary: "Editar un borrador", Body: boardDraftPatchIn{}, Resp: boardItemJSON{}, Desc: "Un issue no se edita desde aquí."},
		"POST " + n + "/items/{item}/convert": {Summary: "Convertir un borrador en issue", Body: boardConvertIn{}, Resp: boardItemJSON{},
			Desc: "Pide además poder abrir issues en ese proyecto (`project.comment`). Un proyecto que exige plantilla responde 422."},
		"PUT " + n + "/items/{item}/archived":    {Summary: "Archivar un issue en el tablero", NoContent: true, Desc: "Sale de las vistas y conserva sus valores."},
		"DELETE " + n + "/items/{item}/archived": {Summary: "Desarchivar un ítem", NoContent: true},
		"GET " + n + "/archived":                 {Summary: "Ítems archivados", List: true, Resp: boardArchivedJSON{}, Query: paged(), Desc: "Los de proyectos que puedes leer, del archivado más reciente al más antiguo; `next_cursor` sigue la lista."},
	} {
		v.Tag, v.Perm = tBoards, authz.OrgProjectCreate
		docs[k] = v
	}
}
