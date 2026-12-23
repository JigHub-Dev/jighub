package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de los tableros de planificación (docs/TABLEROS.md). Va en su propio archivo y se registra
// en la tabla `docs` y en las etiquetas al arrancar, para no tocar el archivo común en cada cambio de esta pieza.

const tBoards = "Tableros"

type boardCreateIn struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"` // private | internal (por defecto) | public (pide ser dueño y project.visibility)
}

type boardCopyIn struct {
	Title  string `json:"title,omitempty"` // sin él, «Copia de …»
	Drafts bool   `json:"drafts,omitempty"`
	Issues bool   `json:"issues,omitempty"`
}

type boardPatchIn struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Visibility  *string `json:"visibility,omitempty"`
	Closed      *bool   `json:"closed,omitempty"`
	// ArchiveAfterDays: archiva solo lo cerrado hace más de estos días; 0 lo apaga.
	ArchiveAfterDays *int `json:"archive_after_days,omitempty"`
	// TextVersion, opcional: con ella, title y description solo se escriben si siguen siendo los leídos.
	TextVersion *string `json:"text_version,omitempty"`
}

type boardFieldIn struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // text | number | date | select | iteration
	Options  []string `json:"options,omitempty"`
	StartsOn string   `json:"starts_on,omitempty"`
	Days     int      `json:"days,omitempty"`
	Count    int      `json:"count,omitempty"`
}

type boardDraftIn struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}

type boardItemIn struct {
	Issue string        `json:"issue,omitempty"` // proyecto#12
	Draft *boardDraftIn `json:"draft,omitempty"`
	// Values pone campos al añadir: nombre o id del campo y su valor.
	Values map[string]any `json:"values,omitempty"`
}

type boardValueIn struct {
	Value any `json:"value"`
}

type boardPositionIn struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

type boardMyViewIn struct {
	Name    string   `json:"name"`
	Layout  string   `json:"layout"` // table | board | roadmap
	Filter  string   `json:"filter,omitempty"`
	Sort    string   `json:"sort,omitempty"`
	Desc    bool     `json:"desc,omitempty"`
	Group   string   `json:"group,omitempty"`
	Columns []string `json:"columns,omitempty"`
	Field   string   `json:"field,omitempty"`
	Dates   string   `json:"dates,omitempty"`
	Start   string   `json:"start,omitempty"`
	Scale   string   `json:"scale,omitempty"` // weeks | months
}

type boardMyViewPatch struct {
	Name    *string   `json:"name,omitempty"`
	Filter  *string   `json:"filter,omitempty"`
	Sort    *string   `json:"sort,omitempty"`
	Desc    *bool     `json:"desc,omitempty"`
	Group   *string   `json:"group,omitempty"`
	Columns *[]string `json:"columns,omitempty"`
	Field   *string   `json:"field,omitempty"`
	Dates   *string   `json:"dates,omitempty"`
	Start   *string   `json:"start,omitempty"`
	Scale   *string   `json:"scale,omitempty"`
}

type boardDefaultViewIn struct {
	View string `json:"view"` // id de una vista del tablero o propia; vacío quita la elegida
}

type boardFieldsOut struct {
	Data []boardFieldJSON `json:"data"`
}

func init() {
	// La etiqueta va antes de «Referencia», que cierra la lista.
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tBoards, "Tableros de planificación: ítems de issues de varios proyectos con campos propios, vistas y orden manual."}, last)
	g := "/api/v1/orgs/{org}/boards"
	for k, v := range map[string]opDoc{
		"GET " + g: {Tag: tBoards, Summary: "Tableros de una organización", Public: true, Perm: authz.OrgRead, List: true, Resp: boardJSON{}, Query: paged(), Desc: "Solo los que puedes leer."},
		"POST " + g: {Tag: tBoards, Summary: "Crear un tablero", Perm: authz.OrgProjectCreate, Body: boardCreateIn{}, Resp: boardJSON{}, Status: 201,
			Desc: "Nace con el campo «Estado» y las vistas Tabla y Tablero."},
		"POST " + g + "/{number}/copy": {Tag: tBoards, Summary: "Copiar un tablero", Perm: authz.OrgProjectCreate, Body: boardCopyIn{}, Resp: boardJSON{}, Status: 201,
			Desc: "Copia privada en la misma organización: campos, opciones, iteraciones, límites de columna, vistas y reglas; con `drafts`, los borradores; con `issues`, los issues de proyectos que puedes leer. Hasta 500 tarjetas (422 si hay más). `items` dice cuántas lleva."},
		"GET " + g + "/{number}":   {Tag: tBoards, Summary: "Un tablero", Public: true, Perm: authz.OrgRead, Resp: boardDetailJSON{}, Desc: "Con sus campos, vistas, reglas y el avance de cada opción o iteración."},
		"PATCH " + g + "/{number}": {Tag: tBoards, Summary: "Cambiar un tablero", Perm: authz.OrgProjectCreate, Body: boardPatchIn{}, Resp: boardJSON{}, Desc: "Título, descripción, visibilidad, cerrarlo y reabrirlo con `closed`, o `archive_after_days` (1 a 365; 0 no archiva solo). Hacerlo público responde 403 `web_only`: se hace en la web, con la identidad confirmada. Con `text_version` (la del tablero), si el título o la descripción ya son otros contesta 409 `text_changed` y no cambia nada."},
		"POST " + g + "/{number}/my-views": {Tag: tBoards, Summary: "Guardar una vista propia", Perm: authz.OrgRead, Body: boardMyViewIn{}, Resp: viewJSON{}, Status: 201,
			Desc: "Solo la ve quien la guarda; no cambia las del tablero. Para quien puede leer el tablero, persona o agente (cada cuenta las suyas). `name` de 1 a 40; hasta 20 por tablero y 200 por organización, y 4 KiB de configuración (422)."},
		"PATCH " + g + "/{number}/my-views/{id}": {Tag: tBoards, Summary: "Cambiar una vista propia", Perm: authz.OrgRead, Body: boardMyViewPatch{}, Resp: viewJSON{},
			Desc: "Lo que no va se queda; el tipo no cambia. La de otra persona o una del tablero responde 404."},
		"DELETE " + g + "/{number}/my-views/{id}": {Tag: tBoards, Summary: "Borrar una vista propia", Perm: authz.OrgRead, NoContent: true,
			Desc: "Si era la elegida para abrir el tablero, deja de haber elegida. La de otra persona responde 404."},
		"PUT " + g + "/{number}/default-view": {Tag: tBoards, Summary: "Elegir en qué vista se me abre el tablero", Perm: authz.OrgRead, Body: boardDefaultViewIn{}, NoContent: true,
			Desc: "Vale una vista del tablero o una propia, y solo para quien llama. `view` vacío vuelve a la primera."},
		"GET " + g + "/{number}/fields": {Tag: tBoards, Summary: "Campos de un tablero", Public: true, Perm: authz.OrgRead, Resp: boardFieldsOut{}},
		"POST " + g + "/{number}/fields": {Tag: tBoards, Summary: "Crear un campo", Perm: authz.OrgProjectCreate, Body: boardFieldIn{}, Resp: boardFieldJSON{}, Status: 201,
			Desc: "Un campo `iteration` genera `count` iteraciones consecutivas de `days` días desde `starts_on`."},
		"DELETE " + g + "/{number}/fields/{field}": {Tag: tBoards, Summary: "Borrar un campo", Perm: authz.OrgProjectCreate, NoContent: true, Query: confirmValues, Desc: "Borra también sus valores, para siempre: con algún valor puesto, sin `confirm_values` no borra (422 con el recuento en `error.details`) y si ya es otro responde 409. `field` es el id o el nombre."},
		"GET " + g + "/{number}/items": {Tag: tBoards, Summary: "Ítems de un tablero", Public: true, Perm: authz.OrgRead, List: true, Resp: boardItemJSON{},
			Query: paged(
				Param{Name: "q", In: "query", Type: "string", Desc: "Filtro: la búsqueda de issues más `campo:valor`, `no:campo`, `proyecto:` e `is:borrador`."},
				Param{Name: "sort", In: "query", Type: "string", Desc: "Columna o nombre de campo por el que ordenar. Sin `sort`, el orden manual del tablero."},
				Param{Name: "order", In: "query", Type: "string", Enum: []string{"asc", "desc"}, Desc: "Sentido del orden."}),
			Desc: "Solo los ítems cuyo proyecto puedes leer. La cabecera `X-Total-Count` trae el total tras el filtro."},
		"GET " + g + "/{number}/schedule": {Tag: tBoards, Summary: "Cronograma de un tablero", Public: true, Perm: authz.OrgRead, Resp: scheduleJSON{},
			Query: []Param{
				{Name: "q", In: "query", Type: "string", Desc: "El mismo filtro que en los ítems."},
				{Name: "iteration", In: "query", Type: "string", Desc: "Campo de iteración (id o nombre). Sin él, el primero; `none`, ninguno."},
				{Name: "start", In: "query", Type: "string", Desc: "Campo de fecha de inicio (id o nombre). Sin él, ninguno."},
				{Name: "date", In: "query", Type: "string", Desc: "Campo de fecha de fin (id o nombre). Sin él, el primero que no sea el de inicio; `none`, ninguno."},
				{Name: "limit", In: "query", Type: "integer", Desc: "Ítems, de 1 a 500 (100 si no dices nada)."},
			},
			Desc: "Ítems por fecha (campo de fecha, iteración o hito del issue, y el inicio propio si se pide), lo que esperan y los hitos con fecha. Solo lo que puedes leer. `truncated` dice que hubo recorte."},
		"GET " + g + "/{number}/charts": {Tag: tBoards, Summary: "Cifras de las gráficas de un tablero", Public: true, Perm: authz.OrgRead, Resp: chartsJSON{},
			Query: []Param{
				{Name: "by", In: "query", Type: "string", Desc: "Reparto: `apertura`, `persona`, `tipo`, `proyecto`, `hito` o un campo de selección o iteración (id o nombre). Sin él, el primer campo."},
				{Name: "q", In: "query", Type: "string", Desc: "El mismo filtro que en los ítems (500 caracteres como mucho)."},
				{Name: "iteration_field", In: "query", Type: "string", Desc: "Campo de iteración (id o nombre). Sin él, el primero; `none`, ninguno."},
				{Name: "iteration", In: "query", Type: "string", Desc: "Id de la iteración del día a día. Sin él, la de hoy o la última empezada."},
			},
			Desc: "Reparto de ítems, hechos frente a total por iteración y el día a día de una. Solo lo que puedes leer. Las personas van por nombre, no por cantidad."},
		"POST " + g + "/{number}/items": {Tag: tBoards, Summary: "Añadir un ítem", Perm: authz.OrgProjectCreate, Body: boardItemIn{}, Resp: boardItemJSON{}, Status: 201,
			Desc: "Un issue por su referencia `proyecto#12`, o un borrador con título. Aplica la regla «al añadir»; después, `values` pone la columna y los campos en la misma petición (`{\"Estado\":\"En curso\"}`), con las reglas de poner un valor. Si un campo o un valor no vale, no se añade nada."},
		"DELETE " + g + "/{number}/items/{item}": {Tag: tBoards, Summary: "Quitar un ítem", Perm: authz.OrgProjectCreate, NoContent: true, Desc: "El issue no se toca. Un borrador se pierde para siempre."},
		"PUT " + g + "/{number}/items/{item}/values/{field}": {Tag: tBoards, Summary: "Poner el valor de un campo", Perm: authz.OrgProjectCreate, Body: boardValueIn{}, NoContent: true,
			Desc: "Texto, número, fecha `AAAA-MM-DD`, nombre de la opción o de la iteración. `null` o vacío lo quita."},
		"PUT " + g + "/{number}/items/{item}/position": {Tag: tBoards, Summary: "Colocar un ítem en el orden manual", Perm: authz.OrgProjectCreate, Body: boardPositionIn{}, NoContent: true,
			Desc: "`before` deja el ítem justo antes del ítem indicado y `after` justo después; no se manda una posición numérica. Si el ítem de referencia ya no está, el ítem se queda donde estaba."},
	} {
		docs[k] = v
	}
}
