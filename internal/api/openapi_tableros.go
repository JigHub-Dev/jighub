package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de los tableros de planificación (docs/TABLEROS.md). Va en su propio archivo y se registra
// en la tabla `docs` y en las etiquetas al arrancar, para no tocar el archivo común en cada cambio de esta pieza.

const tBoards = "Tableros"

type boardCreateIn struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"` // private | internal (por defecto); public solo desde la web (403 web_only)
}

type boardPatchIn struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Visibility  *string `json:"visibility,omitempty"`
	Closed      *bool   `json:"closed,omitempty"`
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
}

type boardValueIn struct {
	Value any `json:"value"`
}

type boardPositionIn struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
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
		"GET " + g + "/{number}":        {Tag: tBoards, Summary: "Un tablero", Public: true, Perm: authz.OrgRead, Resp: boardDetailJSON{}, Desc: "Con sus campos, vistas, reglas y el avance de cada opción o iteración."},
		"PATCH " + g + "/{number}":      {Tag: tBoards, Summary: "Cambiar un tablero", Perm: authz.OrgProjectCreate, Body: boardPatchIn{}, Resp: boardJSON{}, Desc: "Título, descripción, visibilidad, o cerrarlo y reabrirlo con `closed`. Hacerlo público responde 403 `web_only`: se hace en la web, con la identidad confirmada."},
		"GET " + g + "/{number}/fields": {Tag: tBoards, Summary: "Campos de un tablero", Public: true, Perm: authz.OrgRead, Resp: boardFieldsOut{}},
		"POST " + g + "/{number}/fields": {Tag: tBoards, Summary: "Crear un campo", Perm: authz.OrgProjectCreate, Body: boardFieldIn{}, Resp: boardFieldJSON{}, Status: 201,
			Desc: "Un campo `iteration` genera `count` iteraciones consecutivas de `days` días desde `starts_on`."},
		"DELETE " + g + "/{number}/fields/{field}": {Tag: tBoards, Summary: "Borrar un campo", Perm: authz.OrgProjectCreate, NoContent: true, Desc: "Borra también sus valores. `field` es el id o el nombre."},
		"GET " + g + "/{number}/items": {Tag: tBoards, Summary: "Ítems de un tablero", Public: true, Perm: authz.OrgRead, List: true, Resp: boardItemJSON{},
			Query: paged(
				Param{Name: "q", In: "query", Type: "string", Desc: "Filtro: la búsqueda de issues más `campo:valor`, `no:campo`, `proyecto:` e `is:borrador`."},
				Param{Name: "sort", In: "query", Type: "string", Desc: "Columna o nombre de campo por el que ordenar. Sin `sort`, el orden manual del tablero."},
				Param{Name: "order", In: "query", Type: "string", Enum: []string{"asc", "desc"}, Desc: "Sentido del orden."}),
			Desc: "Solo los ítems cuyo proyecto puedes leer. La cabecera `X-Total-Count` trae el total tras el filtro."},
		"POST " + g + "/{number}/items": {Tag: tBoards, Summary: "Añadir un ítem", Perm: authz.OrgProjectCreate, Body: boardItemIn{}, Resp: boardItemJSON{}, Status: 201,
			Desc: "Un issue por su referencia `proyecto#12`, o un borrador con título. Aplica la regla «al añadir»."},
		"DELETE " + g + "/{number}/items/{item}": {Tag: tBoards, Summary: "Quitar un ítem", Perm: authz.OrgProjectCreate, NoContent: true, Desc: "El issue no se toca; un borrador se pierde."},
		"PUT " + g + "/{number}/items/{item}/values/{field}": {Tag: tBoards, Summary: "Poner el valor de un campo", Perm: authz.OrgProjectCreate, Body: boardValueIn{}, NoContent: true,
			Desc: "Texto, número, fecha `AAAA-MM-DD`, nombre de la opción o de la iteración. `null` o vacío lo quita."},
		"PUT " + g + "/{number}/items/{item}/position": {Tag: tBoards, Summary: "Colocar un ítem en el orden manual", Perm: authz.OrgProjectCreate, Body: boardPositionIn{}, NoContent: true,
			Desc: "`before` deja el ítem justo antes del ítem indicado y `after` justo después; no se manda una posición numérica. Si el ítem de referencia ya no está, el ítem se queda donde estaba."},
	} {
		docs[k] = v
	}
}
