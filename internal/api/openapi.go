package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"jighub/internal/authz"
)

// Especificación OpenAPI 3.1 de /api/v1, armada con las mismas estructuras Go que contestan las rutas (por reflexión) y la tabla
// `docs` de abajo. La sirve /api/v1/openapi.json y la pinta la página de referencia de la web. La prueba de openapi_test.go
// comprueba que todo lo documentado existe como ruta y que cada ruta se publica, documentada o no.

// Param es un parámetro de ruta o de consulta.
type Param struct {
	Name     string
	In       string // path | query
	Desc     string
	Type     string // string | integer | boolean
	Enum     []string
	Required bool
}

// Field es un campo de un objeto.
type Field struct {
	Name     string
	Schema   *Schema
	Required bool
}

// Schema es un tipo de dato, ya resuelto.
type Schema struct {
	Kind     string // object | array | string | integer | number | boolean | any
	Format   string
	Name     string // nombre de componente si es un objeto con nombre
	Nullable bool
	Fields   []Field
	Elem     *Schema // array, o valores de un mapa
	Map      bool
}

// Op es una operación documentada.
type Op struct {
	Method, Path string
	ID           string
	Tag          string
	Summary      string
	Desc         string
	Perm         authz.Action // permiso que debe llevar el token ("" ninguno)
	Public       bool         // un anónimo puede llamarla (en proyectos públicos)
	Params       []Param
	Body         *Schema
	Resp         *Schema
	Status       int
	NoContent    bool
	Immutable    bool
	Documented   bool
}

// Group agrupa operaciones por etiqueta.
type Group struct {
	Tag  string
	Desc string
	Ops  []Op
}

// Spec es la especificación resuelta.
type Spec struct {
	Groups     []Group
	Components map[string]*Schema
	BaseURL    string
}

type opDoc struct {
	Tag, Summary, Desc string
	Perm               authz.Action
	Public             bool
	Query              []Param
	Body               any
	Resp               any
	List               bool // la respuesta es una página de Resp
	Status             int
	NoContent          bool
	Immutable          bool
}

// ---- tipos que solo existen para documentar (las rutas leen o devuelven la misma forma con estructuras anónimas) ----

type textIn struct {
	Body string `json:"body"`
}

type reviewIn struct {
	State string `json:"state"` // ok | concern
	Body  string `json:"body,omitempty"`
}

type resolveIn struct {
	Resolution string `json:"resolution,omitempty"`
}

type descriptionOut struct {
	Tx          uint64 `json:"tx"`
	Description string `json:"description"`
}

type idOut struct {
	ID    string `json:"id"`
	State string `json:"state,omitempty"`
}

type mergeOut struct {
	Proposal        propJSON   `json:"proposal"`
	Tx              uint64     `json:"tx"`
	PendingApproval bool       `json:"pending_approval"`
	Fixes           []mergeFix `json:"fixes"` // los `fixes #N` del texto; `closes` false: quedan solo enlazados
	// FixesNote dice por qué algún issue de `fixes` (o de `close_fixes`) no se cierra.
	FixesNote string `json:"fixes_note,omitempty"`
}

type webhookTypesOut struct {
	Data []webhookTypeJSON `json:"data"`
}

var (
	pLimit  = Param{Name: "limit", In: "query", Type: "integer", Desc: "Cuántos elementos por página: de 1 a 100 (30 por defecto)."}
	pCursor = Param{Name: "cursor", In: "query", Type: "string", Desc: "Cursor opaco de la página siguiente, tal como vino en `next_cursor`."}
	pRef    = Param{Name: "ref", In: "query", Type: "string", Desc: "Qué versión leer: `tip` (la punta, por defecto) o un número de cambio (`12` o `@12`). Con un número fijo la respuesta es inmutable."}
	pPath   = Param{Name: "path", In: "query", Type: "string", Desc: "Ruta relativa dentro del proyecto, sin `..` ni barra inicial."}
	pTrunk  = Param{Name: "trunk", In: "query", Type: "string", Desc: "El tronco sobre el que se lee o se escribe (`principal` si falta). Los nombres salen de `GET …/trunks`."}
)

func paged(extra ...Param) []Param { return append([]Param{pLimit, pCursor}, extra...) }

var tagDescs = []struct{ Tag, Desc string }{
	{"Cuenta", "Quién eres según tu token, tus organizaciones y tus avisos."},
	{"Organizaciones", "Organizaciones, sus miembros y sus proyectos."},
	{"Proyectos", "Proyectos y su estado vivo: tronco, enjambre y verificación."},
	{"Tronco y cambios", "El tronco lineal de jig y sus cambios `@N`, con su diff y su autoría. Un `@N` no cambia nunca."},
	{"Conversación de un cambio", "Lo que jighub agrega sobre un `@N`: descripción, comentarios, etiquetas y revisión."},
	{"Estados de CI", "Resultados de una CI externa sobre un `@N`: la CI los reporta, jighub los muestra y los avisa por webhook. No bloquean nada."},
	{"Código", "El árbol, los archivos y la autoría línea a línea en cualquier punto del tronco."},
	{"Issues", "Issues con etiquetas, responsables e hitos."},
	{"Etiquetas", "Etiquetas del proyecto (se heredan de la organización)."},
	{"Propuestas", "Cambios de quien no tiene permiso de escribir en el tronco."},
	{"Versiones y marcadores", "Versiones publicadas (con notas y archivos descargables) y marcadores fijos o móviles del tronco, como `@v1.4` o `@produccion`."},
	{"Troncos", "Los troncos de un proyecto: el principal, los de mantenimiento y los de propuestas."},
	{"Verificación y enjambre", "El verde, los incidentes, las reversiones, las aprobaciones de zona y las carpetas de trabajo de los agentes."},
	{"Webhooks", "Recibe los eventos de un proyecto en tu servidor. Los de una organización entera se manejan desde la web."},
	{"Referencia", "Descripción de la propia API."},
}

const (
	tCuenta = "Cuenta"
	tOrgs   = "Organizaciones"
	tProys  = "Proyectos"
	tTronco = "Tronco y cambios"
	tConv   = "Conversación de un cambio"
	tCI     = "Estados de CI"
	tCodigo = "Código"
	tIssues = "Issues"
	tLabels = "Etiquetas"
	tProps  = "Propuestas"
	tVers   = "Versiones y marcadores"
	tTroncs = "Troncos"
	tVivo   = "Verificación y enjambre"
	tHooks  = "Webhooks"
	tRef    = "Referencia"
)

var projectGroup = "/api/v1/projects/{org}/{project}"

// docs describe cada ruta por su patrón («GET /api/v1/user»).
var docs = map[string]opDoc{
	"GET /api/v1/user": {Tag: tCuenta, Summary: "Tu cuenta", Perm: authz.UserRead, Resp: userJSON{},
		Desc: "La cuenta del token, su responsable si es un agente, el propio token (permisos, proyectos y vencimiento) y tus organizaciones."},
	"GET /api/v1/user/notifications": {Tag: tCuenta, Summary: "Tus notificaciones", Perm: authz.UserRead, List: true, Resp: notificationJSON{},
		Query: paged(Param{Name: "done", In: "query", Type: "boolean", Desc: "`true` incluye las ya hechas."}, Param{Name: "snoozed", In: "query", Type: "boolean", Desc: "`true` incluye las pospuestas (con `snoozed_until`); por defecto no salen hasta que vencen."}),
		Desc:  "La bandeja «Para mirar», las más recientes primero: menciones, incidentes, reversiones, aprobaciones pendientes y resúmenes por tarea. `project` es `organización/proyecto` y falta si el aviso no es de un proyecto. Un token limitado a proyectos u organizaciones (o de una aplicación que una organización no aprobó) solo recibe los de proyectos que alcanza."},
	"GET /api/v1/user/saved-replies": {Tag: tCuenta, Summary: "Tus respuestas guardadas", Perm: authz.UserReplies, List: true, Resp: savedReplyJSON{}, Query: paged(),
		Desc: "Los textos que reutilizas al comentar en issues y propuestas, por título. Son de tu cuenta y solo de una persona: un agente recibe 403."},
	"POST /api/v1/user/saved-replies": {Tag: tCuenta, Summary: "Guardar una respuesta", Perm: authz.UserReplies, Body: savedReplyIn{}, Resp: savedReplyJSON{}, Status: 201,
		Desc: "`title` de 1 a 60 caracteres, único entre tus respuestas sin contar mayúsculas (409 si se repite), y `body` de 1 a 4000. Cada persona guarda hasta 50: la 51 responde 409 `conflict`."},
	"PATCH /api/v1/user/saved-replies/{id}":  {Tag: tCuenta, Summary: "Cambiar una respuesta guardada", Perm: authz.UserReplies, Body: savedReplyIn{}, Resp: savedReplyJSON{}, Desc: "Lo que no mandes se queda como estaba. Las reglas de `title` y `body` son las de crear."},
	"DELETE /api/v1/user/saved-replies/{id}": {Tag: tCuenta, Summary: "Borrar una respuesta guardada", Perm: authz.UserReplies, NoContent: true},
	"GET /api/v1/orgs":                       {Tag: tOrgs, Summary: "Tus organizaciones", Perm: authz.OrgRead, List: true, Resp: orgJSON{}, Query: paged()},
	"GET /api/v1/orgs/{org}":                 {Tag: tOrgs, Summary: "Una organización", Perm: authz.OrgRead, Resp: orgJSON{}},
	"GET /api/v1/orgs/{org}/members":         {Tag: tOrgs, Summary: "Miembros de una organización", Perm: authz.OrgRead, List: true, Resp: memberJSON{}, Query: paged()},
	"GET /api/v1/orgs/{org}/unlinked-names": {Tag: tOrgs, Summary: "Nombres de jig sin vincular", Perm: authz.OrgRead, List: true, Resp: unlinkedNameJSON{}, Query: paged(),
		Desc: "Los nombres que aparecen en los troncos de la organización y todavía no están vinculados a una cuenta, con cuántos cambios, en qué proyectos y el último. Solo para una persona que la administra, con un token sin límite de proyectos. Sin lo traído de git. Vincular y quitar vínculos decide de quién es un cambio y se hace en la web con sesión."},
	"GET /api/v1/orgs/{org}/projects": {Tag: tOrgs, Summary: "Proyectos de una organización", Public: true, Perm: authz.ProjectRead, List: true, Resp: projectJSON{}, Query: paged(), Desc: "Solo los que puedes leer."},
	"GET /api/v1/projects":            {Tag: tProys, Summary: "Proyectos que puedes leer", Public: true, Perm: authz.ProjectRead, List: true, Resp: projectJSON{}, Query: paged()},
	"POST /api/v1/orgs/{org}/projects": {Tag: tOrgs, Summary: "Registrar un proyecto", Perm: authz.OrgProjectCreate, Body: projectCreateIn{}, Resp: projectJSON{}, Status: 201,
		Desc: "Registra en la organización un proyecto de jig que ya existe en `jigd` (`jig_project`, por defecto igual a `slug`). Nace **privado**: la visibilidad la cambia una persona desde la web y no se acepta aquí. En una instalación de varias empresas solo lo hace su administrador. Quien lo registra queda como dueño si es una persona; un agente no recibe rol."},
	"GET " + projectGroup + "/access": {Tag: tProys, Summary: "Accesos directos de un proyecto", Perm: authz.ProjectSettings, List: true, Resp: accessJSON{}, Query: paged(),
		Desc: "Quién tiene qué rol en el proyecto, por acceso directo (personas, agentes y equipos). Solo lectura: dar, cambiar o quitar accesos, la visibilidad y el borrado son de personas con sesión en la web y no existen en la API."},
	"PATCH " + projectGroup:          {Tag: tProys, Summary: "Cambiar el nombre o la descripción", Perm: authz.ProjectSettings, Body: projectPatchIn{}, Resp: projectJSON{}, Desc: "Solo `name` y `description`; lo que no mandes se queda como estaba."},
	"GET " + projectGroup:            {Tag: tProys, Summary: "Un proyecto", Public: true, Perm: authz.ProjectRead, Resp: projectJSON{}, Desc: "Incluye tu rol efectivo y lo que tu token puede hacer aquí (`can`)."},
	"GET " + projectGroup + "/trunk": {Tag: tProys, Summary: "Estado del tronco", Public: true, Perm: authz.ProjectRead, Resp: trunkJSON{}, Desc: "La punta `@N`, el último `@verde`, si hay incidente y cuántos agentes trabajan. `status` resume en una palabra: `green`, `red` o `unverified`."},
	"GET " + projectGroup + "/changes": {Tag: tTronco, Summary: "Cambios del tronco", Public: true, Perm: authz.ProjectRead, List: true, Resp: changeJSON{},
		Query: paged(
			Param{Name: "agent", In: "query", Type: "string", Desc: "Solo los de ese agente."},
			Param{Name: "kind", In: "query", Type: "string", Enum: []string{"land", "revert", "import"}, Desc: "Solo ese tipo de cambio."},
			Param{Name: "label", In: "query", Type: "string", Desc: "Etiquetas separadas por comas; el cambio debe llevarlas todas."},
			Param{Name: "path", In: "query", Type: "string", Desc: "Solo los que tocaron ese archivo (ruta exacta; no vale una carpeta)."},
			Param{Name: "since", In: "query", Type: "string", Desc: "Solo los de hace menos de eso: `2h`, `3d`…"}),
		Desc: "Del más nuevo al más viejo. Cada uno trae sus etiquetas, cuántos comentarios tiene y su estado de revisión. Los filtros llegan a toda la historia, pero cada petición mira un tramo acotado: con filtros una página puede venir corta, o vacía, y traer `next_cursor`. Sigue el cursor hasta que sea `null`."},
	"GET " + projectGroup + "/changes/{tx}": {Tag: tTronco, Summary: "Un cambio", Public: true, Perm: authz.ProjectRead, Resp: changeDetailJSON{}, Query: paged(),
		Desc: "Lo que dijo el agente (motivo, tarea, notas), lo que vio el servidor (prueba, verificación, reversión, aprobación), los archivos tocados, los enlaces y la descripción de jighub. `files` es cuántos archivos tocó; `changed_files` trae una página de ellos (`limit`, `cursor`) y `next_cursor` sigue con el resto (`null` si no hay más). Se revalida con `ETag`."},
	"GET " + projectGroup + "/changes/{tx}/diff": {Tag: tTronco, Summary: "Diff de un cambio", Public: true, Perm: authz.ProjectRead, Resp: diffJSON{}, Immutable: true,
		Query: []Param{{Name: "stat", In: "query", Type: "boolean", Desc: "`true` devuelve solo los totales por archivo, sin texto."}, {Name: "path", In: "query", Type: "string", Desc: "Solo ese archivo."}},
		Desc:  "Un `@N` no cambia nunca: la respuesta se puede guardar 5 minutos si el proyecto es público y no se guarda (`no-store`) si es privado."},
	"GET " + projectGroup + "/compare": {Tag: tTronco, Summary: "Diff entre dos puntos del tronco", Public: true, Perm: authz.ProjectRead, Resp: diffJSON{}, Immutable: true,
		Query: []Param{{Name: "from", In: "query", Type: "integer", Required: true, Desc: "Cambio de partida."}, {Name: "to", In: "query", Type: "integer", Required: true, Desc: "Cambio de llegada (mayor que `from`)."},
			{Name: "stat", In: "query", Type: "boolean", Desc: "`true` devuelve solo los totales."}},
		Desc: "La diferencia neta entre los árboles de `from` y `to`, con renombres."},
	"POST " + projectGroup + "/changes/{tx}/revert": {Tag: tTronco, Summary: "Revertir un cambio", Perm: authz.ProjectLand, Body: revertIn{}, Resp: revertOut{},
		Desc: "Deshace `@tx` sobre la punta como un cambio nuevo; lo que entró después se conserva. `motive` es obligatorio (una línea) y queda en la historia del proyecto para siempre. Con `dry_run: true` no escribe: responde `clean` y, si choca, `conflicts`. Si choca de verdad, 409 `conflict` con los archivos en `error.details` y no entra nada; si la punta ya no contiene el cambio, 409 `nothing_to_revert`; el primer cambio, 422 `no_parent`. Una zona protegida lo retiene: `pending_approval`. La cabecera `Idempotency-Key` hace que repetir el envío no lo duplique."},
	"PUT " + projectGroup + "/changes/{tx}/description": {Tag: tConv, Summary: "Escribir la descripción", Perm: authz.ProjectLand, Body: textIn{}, Resp: descriptionOut{},
		Desc: "La descripción larga (markdown) que jighub agrega al `@N`; el motivo de jig no se toca."},
	"GET " + projectGroup + "/changes/{tx}/comments": {Tag: tConv, Summary: "Conversación de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: threadJSON{}, Query: paged(),
		Desc: "Hilos de comentarios, incluidos los de línea del diff (con su `anchor`)."},
	"POST " + projectGroup + "/changes/{tx}/comments": {Tag: tConv, Summary: "Comentar", Perm: authz.ProjectComment, Body: commentIn{}, Resp: threadJSON{}, Status: 201,
		Desc: "Sin `thread_id` ni `path` abre un hilo; con `thread_id` responde; con `path`, `side` (`old` o `new`) y `line` comenta esa línea del diff."},
	"PUT " + projectGroup + "/changes/{tx}/labels/{label}":    {Tag: tConv, Summary: "Poner una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"DELETE " + projectGroup + "/changes/{tx}/labels/{label}": {Tag: tConv, Summary: "Quitar una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"GET " + projectGroup + "/changes/{tx}/reviews":           {Tag: tConv, Summary: "Revisiones de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: reviewJSON{}, Query: paged()},
	"POST " + projectGroup + "/changes/{tx}/reviews": {Tag: tConv, Summary: "Revisar un cambio", Perm: authz.ProjectLand, Body: reviewIn{}, Resp: idOut{}, Status: 201,
		Desc: "`state` es `ok` (revisado) o `concern` (con reparos; el texto es obligatorio). La revisión es posterior al land: jighub no frena el tronco. El `ok` lo da otra persona: 403 `own_change` si quien llama escribió el cambio o puso algo en él, o es su agente o la persona responsable del agente que lo escribió. `body` se guarda en jighub; en la historia del proyecto, en la ficha del @N, quedan solo el nombre, el resultado y un enlace."},
	"POST " + projectGroup + "/reviews/{id}/resolve": {Tag: tConv, Summary: "Resolver un reparo", Perm: authz.ProjectLand, Body: resolveIn{}, NoContent: true},
	"GET " + projectGroup + "/changes/{tx}/checks": {Tag: tCI, Summary: "Checks de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: checkJSON{}, Query: paged(),
		Desc: "Un check por nombre, con su último estado. `changes/{tx}` y la lista de cambios traen solo el resumen (`checks`: `total`, `success`, `failure`, `pending`)."},
	"POST " + projectGroup + "/changes/{tx}/checks": {Tag: tCI, Summary: "Reportar un check", Perm: authz.ProjectChecks, Body: checkIn{}, Resp: checkJSON{},
		Desc: "Crea el check o, si ya existe uno con ese `name` sobre ese `@N`, lo actualiza. `state`: `pending`, `success`, `failure` o `error`. `name` hasta 80 caracteres, `summary` hasta 280, `url` https opcional. Repetir lo mismo no cambia nada ni avisa. Emite `check.reported`. El `@N` debe existir en el tronco."},
	"GET " + projectGroup + "/changes/{tx}/checks/{name}/history": {Tag: tCI, Summary: "Historial de un check", Public: true, Perm: authz.ProjectRead, List: true, Resp: checkEntryJSON{}, Query: paged(),
		Desc: "Cada reporte que cambió el estado, el resumen o el enlace del check, del primero al último; se guardan los 21 más recientes. `name` va escapado en la ruta (`ci/build` es `ci%2Fbuild`). 404 si el cambio o el check no existen."},
	"GET " + projectGroup + "/tree": {Tag: tCodigo, Summary: "Carpeta del árbol", Public: true, Perm: authz.ProjectRead, Resp: treeJSON{}, Query: []Param{pRef, pPath},
		Desc: "Cada entrada trae el último `@N` que la tocó."},
	"GET " + projectGroup + "/file": {Tag: tCodigo, Summary: "Archivo", Public: true, Perm: authz.ProjectRead, Resp: fileJSON{},
		Query: []Param{pRef, pPath, {Name: "format", In: "query", Type: "string", Enum: []string{"json", "raw"}, Desc: "`raw` devuelve los bytes tal cual (hasta 2 MiB)."}}},
	"GET " + projectGroup + "/blame": {Tag: tCodigo, Summary: "Autoría línea a línea", Public: true, Perm: authz.ProjectRead, Resp: blameJSON{}, Query: []Param{pRef, pPath},
		Desc: "Cada tramo dice qué cambio escribió esas líneas, qué agente (con su modelo y la persona detrás) y por qué (el motivo)."},
	"GET /api/v1/issues": {Tag: tIssues, Summary: "Buscar issues en todos los proyectos", Public: true, Perm: authz.ProjectRead, List: true, Resp: globalIssueJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Misma sintaxis que la de un proyecto, más `proyecto:<slug>`, `org:<slug>` y `menciona:<persona>`; `yo` es quien llama (pide cuenta o token). Por defecto `is:open`."}),
		Desc:  "Solo los issues de proyectos que quien llama puede leer; sin token, los de proyectos públicos. Cada issue trae `org` y `project`. La cabecera `X-Total-Count` trae cuántos cumplen la búsqueda; no hay tope: siguiendo `next_cursor` se llega a todos."},
	"GET " + projectGroup + "/issues": {Tag: tIssues, Summary: "Issues", Public: true, Perm: authz.ProjectRead, List: true, Resp: issueJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Búsqueda con la sintaxis de la web (`is:open`, `tipo:bug`, `etiqueta:…`, `sort:…`). Por defecto `is:open`."}),
		Desc:  "La cabecera `X-Total-Count` trae cuántos cumplen la búsqueda; no hay tope: siguiendo `next_cursor` se llega a todos."},
	"POST " + projectGroup + "/issues": {Tag: tIssues, Summary: "Abrir un issue", Perm: authz.ProjectComment, Body: issueNewIn{}, Resp: issueJSON{}, Status: 201,
		Desc: "Etiquetas, responsables e hito solo se aplican con `project.land`; los de la plantilla se ponen siempre, salvo que quien puede clasificar mande `labels` o `assignees`, que los reemplazan. Con `template` valen las reglas del formulario de la web: `fields` por id (422 `invalid_fields`) y, sin formulario, `body`. Si el proyecto no admite issues en blanco y falta `template`, 422 `template_required`."},
	"GET " + projectGroup + "/issue-templates": {Tag: tIssues, Summary: "Plantillas de issue", Public: true, Perm: authz.ProjectRead, Resp: issueCatalogJSON{},
		Desc: "Las del proyecto (`.jighub/ISSUE_TEMPLATE/`) o las de fábrica, con los campos de cada formulario. `blank_enabled: false` quiere decir que solo se abre con `template`."},
	"GET " + projectGroup + "/issues/{number}":           {Tag: tIssues, Summary: "Un issue", Public: true, Perm: authz.ProjectRead, Resp: issueJSON{}, Desc: "Con la descripción, el hilo y los lands enlazados; un land de otro proyecto trae `project`, o `hidden: true` (sin agente ni motivo) si quien llama no puede leer ese proyecto. `closed_by_project` dice de qué proyecto fue el land que lo cerró y `moved_to`, a dónde se transfirió. Con token, `subscription` dice si quien llama sigue el issue (`subscribed`), lo silenció (`muted`) o no tiene nada."},
	"PATCH " + projectGroup + "/issues/{number}":         {Tag: tIssues, Summary: "Cambiar un issue", Perm: authz.ProjectComment, Body: issueIn{}, Resp: issueJSON{}, Desc: "Cerrar o editar lo propio pide `project.comment`; lo demás, `project.land`. `pinned` fija (hasta 3 abiertos por proyecto; el cuarto responde 409 `conflict`) o desfija el issue arriba de la lista. Una cuenta bloqueada en el proyecto no edita ni cierra, tampoco con un rol."},
	"POST " + projectGroup + "/issues/{number}/comments": {Tag: tIssues, Summary: "Comentar un issue", Perm: authz.ProjectComment, Body: textIn{}, Resp: commentJSON{}, Status: 201},
	"POST " + projectGroup + "/issues/{number}/reactions": {Tag: tIssues, Summary: "Reaccionar a un issue", Perm: authz.ProjectComment, Body: reactionIn{}, Resp: reactionOut{},
		Desc: "Sin `comment_id`, reacciona a la descripción; con él, a un comentario de ese issue. `emoji`: `+1`, `-1`, `risa`, `celebrar`, `confuso`, `corazon`, `cohete` u `ojos`. Es idempotente: repetir la reacción no la quita (`changed` dice si algo cambió). Responde con las cuentas del comentario."},
	"DELETE " + projectGroup + "/issues/{number}/reactions": {Tag: tIssues, Summary: "Quitar una reacción", Perm: authz.ProjectComment, Resp: reactionOut{},
		Query: []Param{{Name: "emoji", In: "query", Type: "string", Required: true, Desc: "La reacción que se quita."}, {Name: "comment_id", In: "query", Type: "string", Desc: "El comentario; sin él, la descripción."}},
		Desc:  "Quita solo la reacción de quien llama. Quitar una que no estaba no falla: `changed` es `false`."},
	"POST " + projectGroup + "/issues/{number}/transfer": {Tag: tIssues, Summary: "Transferir un issue a otro proyecto", Perm: authz.ProjectLand, Body: transferIn{}, Resp: transferOut{}, Status: 201,
		Desc: "Pasa el issue a otro proyecto de la misma organización (`project`: su slug). Pide `project.land` en los dos proyectos; un destino que no se puede leer responde 404. El issue nace en el destino con su título, descripción, comentarios (con su autor y fecha), asignados, las etiquetas que el destino también tenga (por nombre) y el hito del mismo título; lo que no pasó viene en `lost_labels` y `lost_milestone`. El de origen se cierra como `not_planned` y su dirección redirige al nuevo; el detalle del viejo trae `moved_to`. Un issue ya transferido responde 409 `conflict`; el mismo proyecto o uno archivado, 422 `invalid`."},
	"PUT " + projectGroup + "/issues/{number}/subscription": {Tag: tIssues, Summary: "Suscribirse o silenciar un issue", Perm: authz.ProjectRead, Body: subscriptionIn{}, Resp: subscriptionOut{},
		Desc: "`state`: `subscribed` (por defecto, también con cuerpo vacío) o `muted`. Quien comenta, abre, es asignado o es mencionado queda suscrito solo; quien silencia no recibe los avisos del issue, salvo ser asignado y las menciones directas. El detalle del issue dice el estado de quien llama en `subscription`."},
	"DELETE " + projectGroup + "/issues/{number}/subscription": {Tag: tIssues, Summary: "Quitar la suscripción o el silencio", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Vuelve a lo automático: sin suscripción hasta que quien llama comente, la asignen o la mencionen. Es idempotente."},
	"GET " + projectGroup + "/milestones":                   {Tag: tIssues, Summary: "Hitos", Public: true, Perm: authz.ProjectRead, List: true, Resp: milestoneJSON{}, Query: paged()},
	"POST " + projectGroup + "/milestones":                  {Tag: tIssues, Summary: "Crear un hito", Perm: authz.ProjectLand, Body: milestoneIn{}, Resp: milestoneJSON{}, Status: 201},
	"PATCH " + projectGroup + "/milestones/{id}":            {Tag: tIssues, Summary: "Cambiar un hito", Perm: authz.ProjectLand, Body: milestoneIn{}, Resp: milestoneJSON{}},
	"DELETE " + projectGroup + "/milestones/{id}":           {Tag: tIssues, Summary: "Borrar un hito", Perm: authz.ProjectLand, NoContent: true},
	"GET " + projectGroup + "/labels":                       {Tag: tLabels, Summary: "Etiquetas del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: labelFullJSON{}, Query: paged()},
	"POST " + projectGroup + "/labels":                      {Tag: tLabels, Summary: "Crear una etiqueta", Perm: authz.ProjectSettings, Body: labelIn{}, Resp: labelFullJSON{}, Status: 201, Desc: "`color` son seis cifras hexadecimales."},
	"PATCH " + projectGroup + "/labels/{label}":             {Tag: tLabels, Summary: "Cambiar una etiqueta", Perm: authz.ProjectSettings, Body: labelIn{}, Resp: labelFullJSON{}, Desc: "Las del juego de la organización responden 403: se cambian en la web."},
	"DELETE " + projectGroup + "/labels/{label}":            {Tag: tLabels, Summary: "Borrar una etiqueta", Perm: authz.ProjectSettings, NoContent: true, Desc: "Las del juego de la organización responden 403: se quitan en la web."},
	"GET " + projectGroup + "/proposals":                    {Tag: tProps, Summary: "Propuestas", Public: true, Perm: authz.ProjectRead, List: true, Resp: propJSON{}, Query: paged(Param{Name: "state", In: "query", Type: "string", Desc: "`open` (por defecto), `merged`, `closed` o `all`."}, Param{Name: "author", In: "query", Type: "string", Desc: "Solo las de esa cuenta."}, Param{Name: "q", In: "query", Type: "string", Desc: "Búsqueda con la sintaxis de la web (`etiqueta:…`, `autor:…`, `orden:comentadas`, texto libre). `state` y `author` mandan sobre lo mismo en `q`: para buscar con `is:…` manda `state=all`."})},
	"POST " + projectGroup + "/proposals":                   {Tag: tProps, Summary: "Proponer un cambio", Perm: authz.ProjectPropose, Body: propIn{}, Resp: propJSON{}, Status: 201, Desc: "El cuerpo va con `Content-Type: application/json`; con otro tipo, o sin él, contesta 415 sin leerlo. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (422 `invalid`)."},
	"GET " + projectGroup + "/proposals/{number}":           {Tag: tProps, Summary: "Una propuesta", Public: true, Perm: authz.ProjectRead, Resp: propJSON{}},
	"PATCH " + projectGroup + "/proposals/{number}":         {Tag: tProps, Summary: "Cambiar el título o la descripción", Perm: authz.ProjectComment, Body: propPatchIn{}, Resp: propJSON{}, Desc: "Sin subir una versión; vale en una propuesta cerrada. Lo hace quien la propuso o quien puede unir. Con la conversación bloqueada, o ya unida, sin `project.land` contesta 403 `locked`."},
	"POST " + projectGroup + "/proposals/{number}/versions": {Tag: tProps, Summary: "Subir una versión nueva", Perm: authz.ProjectPropose, Body: propVersionIn{}, Resp: propJSON{}, Desc: "El cuerpo va con `Content-Type: application/json`; con otro tipo, o sin él, contesta 415 sin leerlo. `version` es obligatoria: la de la propuesta de la que partiste. Si ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se sube nada. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (422 `invalid`)."},
	"POST " + projectGroup + "/proposals/{number}/close":    {Tag: tProps, Summary: "Cerrar una propuesta", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/reopen":   {Tag: tProps, Summary: "Reabrir una propuesta cerrada", Perm: authz.ProjectPropose, Resp: propJSON{}, Desc: "Quien puede unir reabre cualquiera. Quien la propuso (o responde por el agente) reabre la suya si la cerró ese mismo lado o se cerró por inactividad, y conserva acceso, no está bloqueado y tiene cupo; si no, 403 con el motivo."},
	"POST " + projectGroup + "/proposals/{number}/ready":    {Tag: tProps, Summary: "Marcar un borrador como listo para revisar", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/draft":    {Tag: tProps, Summary: "Devolver una propuesta a borrador", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/merge":    {Tag: tProps, Summary: "Unir una propuesta", Perm: authz.ProjectLand, Body: mergeIn{}, Resp: mergeOut{}, Desc: "`version` es obligatoria: la que revisaste. Si la propuesta ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se une nada. `title` es el título que revisaste: si ya es otro, o si no lo mandas y quien no puede unir lo cambió después de esa versión, 409 `title_changed`. Cierra SOLO los issues que mandes en `close_fixes`, de los que piden el título y la descripción (`fixes #N`) y puedes cerrar; sin la lista no cierra ninguno. El detalle de la propuesta los enseña en `fixes` antes de unir; la respuesta dice cuáles se cierran y, en `fixes_note`, por qué no los demás."},
	"GET " + projectGroup + "/proposals/{number}/comments": {Tag: tProps, Summary: "Conversación de una propuesta", Public: true, Perm: authz.ProjectRead, List: true, Resp: threadJSON{}, Query: paged(),
		Desc: "Hilos de comentarios, incluidos los de línea (en su `anchor`, `tx` es la versión de la propuesta)."},
	"POST " + projectGroup + "/proposals/{number}/comments": {Tag: tProps, Summary: "Comentar una propuesta", Perm: authz.ProjectComment, Body: commentIn{}, Resp: commentJSON{}, Status: 201,
		Desc: "Sin `thread_id` ni `path` abre un hilo; con `thread_id` responde; con `path`, `side` y `line` comenta esa línea."},
	"GET " + projectGroup + "/releases":                {Tag: tVers, Summary: "Versiones", Public: true, Perm: authz.ProjectRead, List: true, Resp: releaseJSON{}, Query: paged()},
	"POST " + projectGroup + "/releases":               {Tag: tVers, Summary: "Crear una versión", Perm: authz.ProjectLand, Body: relIn{}, Resp: releaseJSON{}, Status: 201, Desc: "Un borrador, o publicada de una vez si `publish` es `true`. Al publicarla se crea el marcador fijo de su etiqueta y sale el evento `release.published`."},
	"GET " + projectGroup + "/releases/latest":         {Tag: tVers, Summary: "Última versión publicada", Public: true, Perm: authz.ProjectRead, Resp: releaseJSON{}},
	"GET " + projectGroup + "/releases/{tag}":          {Tag: tVers, Summary: "Una versión", Public: true, Perm: authz.ProjectRead, Resp: releaseJSON{}},
	"PATCH " + projectGroup + "/releases/{tag}":        {Tag: tVers, Summary: "Cambiar el título, las notas o si es preliminar", Perm: authz.ProjectLand, Body: relPatchIn{}, Resp: releaseJSON{}},
	"DELETE " + projectGroup + "/releases/{tag}":       {Tag: tVers, Summary: "Borrar un borrador", Perm: authz.ProjectLand, NoContent: true, Desc: "Solo los borradores: una versión publicada no se borra."},
	"POST " + projectGroup + "/releases/{tag}/publish": {Tag: tVers, Summary: "Publicar un borrador", Perm: authz.ProjectLand, Resp: releaseJSON{}},
	"GET " + projectGroup + "/markers":                 {Tag: tVers, Summary: "Marcadores del tronco", Public: true, Perm: authz.ProjectRead, List: true, Resp: markerJSON{}, Query: paged(pTrunk), Desc: "Sin `trunk`, los de `principal`; con `trunk=nombre`, los de ese tronco."},
	"POST " + projectGroup + "/markers":                {Tag: tVers, Summary: "Crear un marcador", Perm: authz.ProjectLand, Body: markerIn{}, Resp: markerJSON{}, Status: 201, Query: []Param{pTrunk}, Desc: "`kind` es `fixed` (como una tag de git, no se mueve) o `moving`; `reason` es obligatorio y queda en la historia del proyecto para siempre. Con `trunk=nombre` se crea en ese tronco."},
	"POST " + projectGroup + "/markers/{name}/move":    {Tag: tVers, Summary: "Mover un marcador móvil", Perm: authz.ProjectLand, Body: markerIn{}, Resp: markerJSON{}, Desc: "`tx` y `reason` son obligatorios; `reason` queda en la historia del proyecto para siempre."},
	"DELETE " + projectGroup + "/markers/{name}":       {Tag: tVers, Summary: "Borrar un marcador", Perm: authz.ProjectLand, NoContent: true, Query: []Param{{Name: "reason", In: "query", Type: "string", Required: true, Desc: "Por qué se borra. Queda en la historia del proyecto para siempre."}}},
	"GET " + projectGroup + "/trunks":                  {Tag: tTroncs, Summary: "Troncos del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: trunkItemJSON{}, Query: paged(), Desc: "Lo que da jig de cada tronco (propósito, origen, punta, verde, incidente, quién lo creó, cierre) más cuántos cambios le faltan por injertar (`ahead`), los injertos que salieron y entraron, y el aviso de cierre por inactividad (`closes_at`). `open` y `max` son el cupo del proyecto (`[trunks] max` en jig.toml)."},
	"POST " + projectGroup + "/trunks":                 {Tag: tTroncs, Summary: "Crear un tronco", Perm: authz.ProjectLand, Body: trunkIn{}, Resp: trunkItemJSON{}, Status: 201, Desc: "`origin` es `tronco@N` o `@N` (vacío: la punta de `principal`). Con el máximo de troncos abiertos o el cupo por responsable alcanzados responde 429 `trunk_limit`; un nombre ya usado, 409. `purpose` queda en la historia del proyecto para siempre."},
	"POST " + projectGroup + "/trunks/{name}/close":    {Tag: tTroncs, Summary: "Cerrar un tronco", Perm: authz.ProjectLand, Body: trunkCloseIn{}, Resp: trunkItemJSON{}, Desc: "Un tronco cerrado queda de solo lectura y no se reabre. `grafted_to` anota dónde terminó el trabajo; `reason`, el motivo, que queda en la historia del proyecto para siempre. Un nombre con barra (`propuesta/3`) se escribe con `%2F`."},
	"GET " + projectGroup + "/swarm": {Tag: tVivo, Summary: "Enjambre", Public: true, Perm: authz.ProjectRead, Resp: swarmJSON{},
		Desc: "Las carpetas de trabajo de los agentes: quién, en qué tarea, sobre qué `@N` y qué archivos lleva sin entrar."},
	"GET " + projectGroup + "/verification": {Tag: tVivo, Summary: "Verificación", Public: true, Perm: authz.ProjectRead, Resp: verifyJSON{},
		Desc: "El `@verde`, el incidente abierto con sus sospechosos, la última corrida y las reversiones recientes."},
	"GET " + projectGroup + "/verification/runs": {Tag: tVivo, Summary: "Corridas del verificador", Public: true, Perm: authz.ProjectRead, List: true, Resp: runJSON{}, Query: paged()},
	"GET " + projectGroup + "/approvals": {Tag: tVivo, Summary: "Aprobaciones de zona", Perm: authz.ProjectRead, List: true, Resp: approvalJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Enum: []string{"pending", "approved", "landed", "rejected", "blocked"}, Desc: "Solo ese estado."}),
		Desc:  "Los cambios retenidos por una zona de jig y en qué quedaron."},
	"POST " + projectGroup + "/approvals/{id}/approve": {Tag: tVivo, Summary: "Aprobar un cambio retenido", Perm: authz.ProjectApprove, Resp: decisionJSON{},
		Desc: "Solo una **persona** (un token de agente recibe 403) que no sea quien escribió el cambio ni responda en persona por el agente que lo escribió (`own_change`); de un agente de una organización deciden sus dueños y los mantenedores del proyecto. Repetirlo no cambia nada (`already: true`); si ya se rechazó, 409 `already_decided`. Queda quién decidió en jig y en la auditoría."},
	"POST " + projectGroup + "/approvals/{id}/reject": {Tag: tVivo, Summary: "Rechazar un cambio retenido", Perm: authz.ProjectApprove, Body: rejectIn{}, Resp: decisionJSON{},
		Desc: "Las mismas reglas que aprobar. `reason` es obligatorio y queda en la historia del proyecto para siempre; el agente recupera su cambio con `jig reclaim`."},
	"GET " + projectGroup + "/events": {Tag: tVivo, Summary: "Eventos del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: eventJSON{},
		Query: paged(Param{Name: "start", In: "query", Type: "string", Enum: []string{"now"}, Desc: "Sin `cursor`: `now` no devuelve nada y da el cursor de este momento, para recoger solo lo que pase después."}),
		Desc:  "Los tipos de un webhook, para quien no puede recibirlos (un bot en la máquina de una persona) y sondea. Va del más viejo al más nuevo y `next_cursor` **siempre** viene (aunque la página esté vacía): guárdalo y vuelve a llamar con él. Los de issues, comentarios, propuestas, versiones, checks y verificador traen en `data` solo números e identificadores, sin títulos ni cuerpos: el texto se pide por su ruta. Los eventos no vencen; los de algo que ya no puedes leer no salen."},
	"GET " + projectGroup + "/trash": {Tag: tProys, Summary: "Comentarios borrados sin eliminar", Perm: authz.ProjectSettings, List: true, Resp: trashJSON{}, Query: paged(),
		Desc: "Sin el texto: dónde estaba, quién lo borró, cuándo y cuánto ocupa. `purge_at` solo viene si la instalación elimina lo borrado. Eliminar antes va solo por la web."},
	"GET /api/v1/webhook-event-types":   {Tag: tHooks, Summary: "Tipos de evento", Public: true, Resp: webhookTypesOut{}, Desc: "Los tipos que puede recibir un webhook, con los campos de `data` de cada uno."},
	"GET " + projectGroup + "/webhooks": {Tag: tHooks, Summary: "Webhooks del proyecto", Perm: authz.ProjectSettings, List: true, Resp: webhookJSON{}, Query: paged()},
	"POST " + projectGroup + "/webhooks": {Tag: tHooks, Summary: "Crear un webhook", Perm: authz.ProjectSettings, Body: webhookIn{}, Resp: webhookJSON{}, Status: 201,
		Desc: "La respuesta trae el `secret` de firma **una sola vez**. Con `format` `slack` o `discord` y sin `events`, recibe solo excepciones (rojo, incidentes, reversiones, reparos y aprobaciones). `labels` (opcional, hasta 10 nombres de etiquetas del proyecto, sin distinguir mayúsculas) limita los eventos de cambios, issues y propuestas a los que lleven alguna de ellas."},
	"GET " + projectGroup + "/webhooks/{id}":                       {Tag: tHooks, Summary: "Un webhook", Perm: authz.ProjectSettings, Resp: webhookJSON{}},
	"PATCH " + projectGroup + "/webhooks/{id}":                     {Tag: tHooks, Summary: "Cambiar un webhook", Perm: authz.ProjectSettings, Body: webhookIn{}, Resp: webhookJSON{}, Desc: "`active: true` reanuda un webhook pausado por fallos. `labels: []` quita el filtro por etiqueta."},
	"DELETE " + projectGroup + "/webhooks/{id}":                    {Tag: tHooks, Summary: "Borrar un webhook", Perm: authz.ProjectSettings, NoContent: true},
	"POST " + projectGroup + "/webhooks/{id}/rotate-secret":        {Tag: tHooks, Summary: "Rotar el secreto", Perm: authz.ProjectSettings, Resp: webhookJSON{}, Desc: "El secreto anterior deja de valer ya."},
	"POST " + projectGroup + "/webhooks/{id}/ping":                 {Tag: tHooks, Summary: "Enviar una prueba", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Status: 202},
	"GET " + projectGroup + "/webhooks/{id}/deliveries":            {Tag: tHooks, Summary: "Historial de entregas", Perm: authz.ProjectSettings, List: true, Resp: deliveryJSON{}, Query: paged(), Desc: "Las de los últimos 30 días, de la más nueva a la más vieja."},
	"GET " + projectGroup + "/webhooks/{id}/deliveries/{delivery}": {Tag: tHooks, Summary: "Una entrega", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Desc: "Con el cuerpo enviado, el extracto de la respuesta y cada intento."},
	"POST " + projectGroup + "/webhooks/{id}/deliveries/{delivery}/redeliver": {Tag: tHooks, Summary: "Reenviar una entrega", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Status: 202,
		Desc: "Crea una entrega nueva con el mismo evento (mismo `Jighub-Event-Id`), también si el webhook está pausado."},
	"GET /api/v1/openapi.json": {Tag: tRef, Summary: "Esta especificación", Public: true, Desc: "OpenAPI 3.1 en JSON."},
}

var pathParamDocs = map[string]string{
	"org": "Identificador de la organización.", "project": "Identificador del proyecto dentro de la organización.",
	"tx": "Número de cambio (`12` o `@12`).", "number": "Número del issue o de la propuesta.", "id": "Identificador.",
	"label": "Nombre de la etiqueta.", "name": "Nombre del marcador o del check; el del check va escapado en la ruta (`ci/build` es `ci%2Fbuild`).", "delivery": "Identificador de la entrega.",
}

var pathParamRE = regexp.MustCompile(`\{([a-z]+)\}`)

// ---- reflexión ----

type builder struct{ comps map[string]*Schema }

var timeType = reflect.TypeOf(time.Time{})
var rawType = reflect.TypeOf(json.RawMessage{})

func compName(t reflect.Type) string {
	n := t.Name()
	if i := strings.Index(n, "["); i >= 0 { // Page[...]
		inner := n[i+1 : len(n)-1]
		if j := strings.LastIndex(inner, "."); j >= 0 {
			inner = inner[j+1:]
		}
		return titleName(inner) + n[:i]
	}
	return titleName(n)
}

func titleName(n string) string {
	n = strings.TrimSuffix(n, "JSON")
	if strings.HasSuffix(n, "In") && len(n) > 2 {
		n = n[:len(n)-2] + "Input"
	}
	if n == "" {
		return n
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

func (b *builder) schema(t reflect.Type) *Schema {
	nullable := false
	for t.Kind() == reflect.Ptr {
		t, nullable = t.Elem(), true
	}
	s := b.base(t)
	if nullable {
		c := *s
		c.Nullable = true
		return &c
	}
	return s
}

func (b *builder) base(t reflect.Type) *Schema {
	switch {
	case t == timeType:
		return &Schema{Kind: "string", Format: "date-time"}
	case t == rawType:
		return &Schema{Kind: "any"}
	}
	switch t.Kind() {
	case reflect.String:
		return &Schema{Kind: "string"}
	case reflect.Bool:
		return &Schema{Kind: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &Schema{Kind: "integer", Format: "int64"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Kind: "number"}
	case reflect.Interface:
		return &Schema{Kind: "any"}
	case reflect.Slice, reflect.Array:
		return &Schema{Kind: "array", Elem: b.schema(t.Elem())}
	case reflect.Map:
		return &Schema{Kind: "object", Map: true, Elem: b.schema(t.Elem())}
	case reflect.Struct:
		name := compName(t)
		if _, seen := b.comps[name]; !seen && name != "" {
			obj := &Schema{Kind: "object", Name: name}
			b.comps[name] = obj // antes de recorrer, por si el tipo se refiere a sí mismo
			obj.Fields = b.fields(t)
		}
		if name == "" {
			return &Schema{Kind: "object", Fields: b.fields(t)}
		}
		return b.comps[name]
	}
	return &Schema{Kind: "any"}
}

func (b *builder) fields(t reflect.Type) []Field {
	var out []Field
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		// Como encoding/json: una estructura embebida aporta sus campos aunque su tipo no sea exportado.
		if !f.IsExported() && !(f.Anonymous && f.Type.Kind() == reflect.Struct) {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			out = append(out, b.fields(f.Type)...)
			continue
		}
		if name == "" {
			name = f.Name
		}
		out = append(out, Field{Name: name, Schema: b.schema(f.Type), Required: !strings.Contains(opts, "omitempty") && !strings.Contains(opts, "omitzero")})
	}
	return out
}

// Build resuelve la especificación de una API ya armada. Las rutas sin documentar salen con un resumen mínimo.
func (a *API) Build() Spec {
	a.specMu.Lock()
	defer a.specMu.Unlock()
	if a.spec == nil {
		sp := a.build()
		a.spec = &sp
	}
	return *a.spec
}

func (a *API) build() Spec {
	b := &builder{comps: map[string]*Schema{}}
	sp := Spec{Components: b.comps, BaseURL: strings.TrimRight(a.d.BaseURL, "/")}
	idx := map[string]int{}
	for _, g := range tagDescs {
		idx[g.Tag] = len(sp.Groups)
		sp.Groups = append(sp.Groups, Group{Tag: g.Tag, Desc: g.Desc})
	}
	patterns := a.Routes()
	// La propia especificación se sirve fuera del registro de rutas de lectura, pero se documenta igual.
	patterns = append(patterns, "GET /api/v1/openapi.json")
	seen := map[string]bool{}
	for _, pat := range patterns {
		if seen[pat] {
			continue
		}
		seen[pat] = true
		method, path, _ := strings.Cut(pat, " ")
		d, documented := docs[pat]
		op := Op{Method: method, Path: path, Tag: d.Tag, Summary: d.Summary, Desc: d.Desc, Perm: d.Perm, Public: d.Public, Status: d.Status, NoContent: d.NoContent, Immutable: d.Immutable, Documented: documented}
		if !documented {
			op.Tag, op.Summary = tRef, method+" "+path
		}
		if op.Status == 0 {
			op.Status = 200
			if op.NoContent {
				op.Status = 204
			}
		}
		op.ID = operationID(method, path)
		for _, m := range pathParamRE.FindAllStringSubmatch(path, -1) {
			op.Params = append(op.Params, Param{Name: m[1], In: "path", Type: "string", Required: true, Desc: pathParamDocs[m[1]]})
		}
		op.Params = append(op.Params, d.Query...)
		if d.Body != nil {
			op.Body = b.schema(reflect.TypeOf(d.Body))
		}
		if d.Resp != nil {
			rt := reflect.TypeOf(d.Resp)
			if d.List {
				op.Resp = &Schema{Kind: "object", Name: titleName(rt.Name()) + "Page", Fields: []Field{
					{Name: "data", Required: true, Schema: &Schema{Kind: "array", Elem: b.schema(rt)}},
					{Name: "next_cursor", Required: true, Schema: &Schema{Kind: "string", Nullable: true}},
				}}
				b.comps[op.Resp.Name] = op.Resp
			} else {
				op.Resp = b.schema(rt)
			}
		}
		gi, ok := idx[op.Tag]
		if !ok {
			gi = idx[tRef]
		}
		sp.Groups[gi].Ops = append(sp.Groups[gi].Ops, op)
	}
	b.schema(reflect.TypeOf(ErrorBody{}))
	return sp
}

// DocumentedPatterns lista las rutas que la tabla de documentación describe (la prueba comprueba que todas existen).
func DocumentedPatterns() []string {
	out := make([]string, 0, len(docs))
	for k := range docs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func operationID(method, path string) string {
	p := strings.TrimPrefix(path, "/api/v1/")
	p = strings.NewReplacer("{", "", "}", "", "/", "_", "-", "_", ".", "_").Replace(p)
	return strings.ToLower(method) + "_" + p
}

// ---- JSON OpenAPI ----

func (s *Schema) json(top bool) map[string]any {
	if s.Name != "" && !top {
		ref := map[string]any{"$ref": "#/components/schemas/" + s.Name}
		if s.Nullable {
			return map[string]any{"oneOf": []any{ref, map[string]any{"type": "null"}}}
		}
		return ref
	}
	out := map[string]any{}
	t := s.Kind
	switch s.Kind {
	case "any":
		return map[string]any{}
	case "object":
		out["type"] = "object"
		if s.Map {
			out["additionalProperties"] = s.Elem.json(false)
		} else {
			props := map[string]any{}
			var req []string
			for _, f := range s.Fields {
				props[f.Name] = f.Schema.json(false)
				if f.Required {
					req = append(req, f.Name)
				}
			}
			out["properties"] = props
			if len(req) > 0 {
				out["required"] = req
			}
		}
	case "array":
		out["type"] = "array"
		out["items"] = s.Elem.json(false)
	default:
		out["type"] = t
		if s.Format != "" {
			out["format"] = s.Format
		}
	}
	if s.Nullable && s.Kind != "object" {
		out["type"] = []any{t, "null"}
	}
	return out
}

// OpenAPI devuelve el documento OpenAPI 3.1.
func (sp Spec) OpenAPI(version string) map[string]any {
	paths := map[string]any{}
	for _, g := range sp.Groups {
		for _, op := range g.Ops {
			oa := map[string]any{"tags": []string{g.Tag}, "summary": op.Summary, "operationId": op.ID}
			desc := op.Desc
			if op.Perm != "" {
				note := "Permiso del token: `" + string(op.Perm) + "`."
				if op.Public {
					note = "Permiso del token: `" + string(op.Perm) + "`; en un proyecto público se lee también sin token."
				}
				desc = strings.TrimSpace(desc + "\n\n" + note)
				oa["x-required-permission"] = string(op.Perm)
			}
			if desc != "" {
				oa["description"] = desc
			}
			switch {
			case op.Public:
				oa["security"] = []any{map[string]any{}, map[string]any{"bearerAuth": []any{}}}
			default:
				oa["security"] = []any{map[string]any{"bearerAuth": []any{}}}
			}
			if len(op.Params) > 0 {
				ps := make([]any, 0, len(op.Params))
				for _, p := range op.Params {
					sch := map[string]any{"type": p.Type}
					if len(p.Enum) > 0 {
						sch["enum"] = p.Enum
					}
					pm := map[string]any{"name": p.Name, "in": p.In, "required": p.Required || p.In == "path", "schema": sch}
					if p.Desc != "" {
						pm["description"] = p.Desc
					}
					ps = append(ps, pm)
				}
				oa["parameters"] = ps
			}
			if op.Body != nil {
				oa["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": op.Body.json(false)}}}
			}
			resps := map[string]any{}
			ok := map[string]any{"description": "Correcto."}
			if op.NoContent {
				ok["description"] = "Hecho, sin cuerpo."
			} else if op.Resp != nil {
				ok["content"] = map[string]any{"application/json": map[string]any{"schema": op.Resp.json(false)}}
			} else {
				ok["content"] = map[string]any{"application/json": map[string]any{"schema": map[string]any{}}}
			}
			hdr := map[string]any{"ETag": map[string]any{"description": "Huella del contenido: mándala en `If-None-Match` para recibir 304.", "schema": map[string]any{"type": "string"}}}
			if op.Method == "GET" {
				ok["headers"] = hdr
				resps["304"] = map[string]any{"description": "No cambió desde tu `If-None-Match`."}
			}
			resps[itoa(op.Status)] = ok
			errRef := map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}
			for code, d := range map[string]string{"400": "Petición mal formada o cursor inválido.", "401": "Falta el token o no es válido.", "403": "El token no permite esto.",
				"404": "No existe, o no tienes acceso (un proyecto privado se ve igual que uno inexistente).", "422": "Los datos no son válidos.", "429": "Pasaste el límite de uso; mira `Retry-After`."} {
				if (code == "401" && op.Public) || (code == "422" && op.Method == "GET") {
					continue
				}
				if code == "403" && blockedWhenArchived(op.Method, op.Path) {
					d += " `" + codeArchived + "`: el proyecto está archivado y es de solo lectura."
				}
				resps[code] = map[string]any{"description": d, "content": errRef}
			}
			oa["responses"] = resps
			item, _ := paths[op.Path].(map[string]any)
			if item == nil {
				item = map[string]any{}
				paths[op.Path] = item
			}
			item[strings.ToLower(op.Method)] = oa
		}
	}
	schemas := map[string]any{}
	names := make([]string, 0, len(sp.Components))
	for n := range sp.Components {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		schemas[n] = sp.Components[n].json(true)
	}
	if e, ok := schemas["ErrorBody"]; ok {
		schemas["Error"] = e
		delete(schemas, "ErrorBody")
	}
	tags := make([]any, 0, len(sp.Groups))
	for _, g := range sp.Groups {
		tags = append(tags, map[string]any{"name": g.Tag, "description": g.Desc})
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "API de jighub", "version": version,
			"description": "API REST de jighub: proyectos de jig, su tronco lineal, el código con su autoría, issues, propuestas, verificación y webhooks.\n\nToken: `Authorization: Bearer jh_pat_…` (o `jh_agt_…` de un agente). Listas por cursor `{data, next_cursor}`; errores `{error: {code, message, request_id}}`; límites por token en `X-RateLimit-*`."},
		"servers":    []any{map[string]any{"url": sp.BaseURL}},
		"tags":       tags,
		"paths":      paths,
		"components": map[string]any{"schemas": schemas, "securitySchemes": map[string]any{"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "description": "Token largo de una persona (`jh_pat_…`) o de un agente (`jh_agt_…`). Nunca en la dirección."}}},
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// serveSpec contesta /api/v1/openapi.json.
func (a *API) serveSpec(w http.ResponseWriter, r *http.Request, c caller) {
	ok(w, a.Build().OpenAPI(a.d.Version))
}
