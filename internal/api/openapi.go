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
	Upload       string // tipo del archivo que se sube como cuerpo
	Download     string // tipo del archivo que se baja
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
	// Upload y Download: el cuerpo o la respuesta son un archivo de ese tipo y no JSON. El SDK no las genera.
	Upload, Download string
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

// pThreadID y pThreadCursor: las páginas de una conversación.
var (
	pThreadID     = Param{Name: "thread_id", In: "query", Type: "string", Desc: "Un solo hilo, con las respuestas que siguen a `cursor`."}
	pThreadCursor = Param{Name: "cursor", In: "query", Type: "string", Desc: "Cursor de la página siguiente del hilo, tal como vino en `thread_next_cursor`."}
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
	{"Paquetes", "Lo que un proyecto publica para instalar (npm y archivos). Publicar e instalar van por los registros `/registry/npm/` y `/registry/generic/`."},
	{"Troncos", "Los troncos de un proyecto: el principal, los de mantenimiento y los de propuestas."},
	{"Verificación y enjambre", "El verde, los incidentes, las reversiones, las aprobaciones de zona y las carpetas de trabajo de los agentes."},
	{"Webhooks", "Recibe los eventos de un proyecto en tu servidor. Los de una organización entera se manejan desde la web."},
	{"Automatizaciones", "Reglas sin código sobre issues y tableros: al etiquetar, al cerrar o tras días sin actividad."},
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
	tPkgs   = "Paquetes"
	tVivo   = "Verificación y enjambre"
	tHooks  = "Webhooks"
	tAutos  = "Automatizaciones"
	tRef    = "Referencia"
)

var projectGroup = "/api/v1/projects/{org}/{project}"

// docs describe cada ruta por su patrón («GET /api/v1/user»).
var docs = map[string]opDoc{
	"GET /api/v1/user": {Tag: tCuenta, Summary: "Tu cuenta", Perm: authz.UserRead, Resp: userJSON{},
		Desc: "La cuenta del token, su responsable si es un agente, el propio token (permisos, proyectos y vencimiento) y tus organizaciones."},
	"GET /api/v1/user/limits": {Tag: tCuenta, Summary: "Tus topes de agente", Resp: agentLimitsJSON{},
		Desc: "Los topes que te puso quien responde por ti (cambios por hora y archivos por cambio) y si ahora estás parado y por qué. Solo lectura: se cambian en la web. Si el token no es de un agente, todo a cero."},
	"GET /api/v1/user/notifications": {Tag: tCuenta, Summary: "Tus notificaciones", Perm: authz.UserRead, List: true, Resp: notificationJSON{},
		Query: paged(Param{Name: "done", In: "query", Type: "boolean", Desc: "`true` incluye las ya hechas."}, Param{Name: "snoozed", In: "query", Type: "boolean", Desc: "`true` incluye las pospuestas (con `snoozed_until`); por defecto no salen hasta que vencen."}),
		Desc:  "La bandeja «Para mirar», las más recientes primero y lo hecho al final: menciones y respuestas de la conversación, incidentes, reversiones, aprobaciones pendientes y resúmenes por tarea. El `id` es texto: un número en los avisos de jighub y un uuid en las menciones. Una mención no trae el título de una discusión, y su `state` es `nueva` o `hecha` (leída). `project` es `organización/proyecto` y falta si el aviso no es de un proyecto. Un token limitado a proyectos u organizaciones (o de una aplicación que una organización no aprobó) solo recibe los de proyectos que alcanza."},
	"GET /api/v1/user/subscriptions": {Tag: tCuenta, Summary: "Lo que sigues o silencias", Perm: authz.UserRead, List: true, Resp: subscriptionItemJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Desc: "Solo lo que sigues o solo lo silenciado.", Enum: []string{"subscribed", "muted"}},
			Param{Name: "reason", In: "query", Type: "string", Desc: "Por qué está en la lista.", Enum: []string{"manual", "author", "comment", "assigned", "mention"}},
			Param{Name: "project", In: "query", Type: "string", Desc: "Solo un proyecto, como `organización/proyecto`."}),
		Desc: "Las suscripciones y silencios de quien llama, lo más reciente primero, hasta 10 000. Solo de proyectos que este token puede leer."},
	"GET /api/v1/user/subscriptions/projects": {Tag: tCuenta, Summary: "Los proyectos que observas", Perm: authz.UserRead, List: true, Resp: watchedProjectJSON{},
		Query: paged(Param{Name: "level", In: "query", Type: "string", Desc: "Solo los que observas con ese nivel.", Enum: []string{"todo", "excepciones", "silencio"}}),
		Desc:  "Los proyectos enteros que sigue quien llama y que este token puede leer, por nombre. Para cambiar el nivel o dejar de observar están `PUT` y `DELETE …/watch`."},
	"GET /api/v1/user/today": {Tag: tCuenta, Summary: "Resumen del día", Perm: authz.UserRead, Resp: todayJSON{},
		Desc: "Lo de las últimas 24 horas de tu cuenta y de tus agentes, lo revertido y lo que te espera. Solo cuenta proyectos que el token alcanza. `email_enabled` dice si el correo diario está encendido; se cambia en la web. Un agente recibe 403."},
	"PUT /api/v1/user/notifications/{id}": {Tag: tCuenta, Summary: "Marcar o guardar un aviso", Perm: authz.UserNotifications, Body: notificationMark{}, Resp: notificationMarked{},
		Desc: "Manda `state` (`vista` o `hecha`) o `saved` (`true` guarda, `false` quita de «Guardados»), no los dos. Solo los avisos de quien llama (un agente, los suyos, no los de su responsable) y que este token puede leer; si no, 404. En una mención (`id` uuid), `hecha` la marca leída y `vista` también, salvo que esté guardada o pospuesta, que se queda como está. Marcar `vista` una ya hecha no la reabre, y marcar `hecha` un aviso guardado lo quita de guardados. Un aviso hecho o un resumen no se guardan: la respuesta trae `saved` en falso."},
	"GET /api/v1/user/saved-replies": {Tag: tCuenta, Summary: "Tus respuestas guardadas", Perm: authz.UserReplies, List: true, Resp: savedReplyJSON{}, Query: paged(),
		Desc: "Los textos que reutilizas al comentar en issues y propuestas, por título. Son de tu cuenta y solo de una persona: un agente recibe 403."},
	"POST /api/v1/user/saved-replies": {Tag: tCuenta, Summary: "Guardar una respuesta", Perm: authz.UserReplies, Body: savedReplyIn{}, Resp: savedReplyJSON{}, Status: 201,
		Desc: "`title` de 1 a 60 caracteres, único entre tus respuestas sin contar mayúsculas (409 si se repite), y `body` de 1 a 4000. Cada persona guarda hasta 50: la 51 responde 409 `conflict`."},
	"PATCH /api/v1/user/saved-replies/{id}":  {Tag: tCuenta, Summary: "Cambiar una respuesta guardada", Perm: authz.UserReplies, Body: savedReplyIn{}, Resp: savedReplyJSON{}, Desc: "Lo que no mandes se queda como estaba. Las reglas de `title` y `body` son las de crear."},
	"DELETE /api/v1/user/saved-replies/{id}": {Tag: tCuenta, Summary: "Borrar una respuesta guardada", Perm: authz.UserReplies, NoContent: true},
	"GET /api/v1/orgs":                       {Tag: tOrgs, Summary: "Tus organizaciones", Perm: authz.OrgRead, List: true, Resp: orgJSON{}, Query: paged()},
	"GET /api/v1/orgs/{org}":                 {Tag: tOrgs, Summary: "Una organización", Perm: authz.OrgRead, Resp: orgJSON{}},
	"GET /api/v1/orgs/{org}/members":         {Tag: tOrgs, Summary: "Miembros de una organización", Perm: authz.OrgRead, List: true, Resp: memberJSON{}, Query: paged()},
	"GET /api/v1/orgs/{org}/outside-collaborators": {Tag: tOrgs, Summary: "Colaboradores externos", Perm: authz.OrgRead, List: true, Resp: outsideJSON{}, Query: paged(),
		Desc: "Cuentas que no son miembros y tienen un rol a su nombre en proyectos de la organización, con cada acceso. Solo una persona dueña de la organización, con un token sin límite de proyectos. Sin las invitaciones pendientes; quitar y pasar a miembro es de la web."},
	"GET /api/v1/orgs/{org}/rules": {Tag: tOrgs, Summary: "Reglas de una organización", Perm: authz.OrgRead, Resp: orgRulesJSON{},
		Desc: "El mínimo que la organización pide a todos sus proyectos. Solo lectura: se cambian en la web."},
	"GET /api/v1/orgs/{org}/rules/violations": {Tag: tOrgs, Summary: "Lo que no cumple las reglas", Perm: authz.OrgRead, List: true, Resp: ruleViolationJSON{}, Query: paged(),
		Desc: "Solo para dueños. Proyectos más abiertos que el tope, credenciales más largas, espejos que la revisión detiene y personas sin segundo paso. Nada se cambia solo."},
	"GET " + projectGroup + "/autolinks": {Tag: tProys, Summary: "Referencias automáticas de un proyecto", Perm: authz.ProjectSettings, List: true, Resp: autolinkJSON{}, Query: paged(),
		Desc: "Prefijos que, seguidos de un número, se muestran como enlace en los issues, comentarios, propuestas y motivos del proyecto. Las ve y las cambia quien lo administra."},
	"POST " + projectGroup + "/autolinks": {Tag: tProys, Summary: "Añadir una referencia automática", Perm: authz.ProjectSettings, Body: autolinkIn{}, Resp: autolinkJSON{}, Status: 201,
		Desc: "`url_template` empieza por `https://` o `http://`, lleva `<num>` fuera del nombre del servidor y no admite usuario ni contraseña. Como mucho 20 por proyecto; 409 si el prefijo ya está o no caben más. jighub no visita la dirección."},
	"PATCH " + projectGroup + "/autolinks/{id}": {Tag: tProys, Summary: "Cambiar una referencia automática", Perm: authz.ProjectSettings, Body: autolinkIn{}, Resp: autolinkJSON{},
		Desc: "Lo que no mandes (o mandes vacío) se queda como estaba. Las reglas son las de añadir; 409 si otra referencia del proyecto ya usa el prefijo."},
	"DELETE " + projectGroup + "/autolinks/{id}": {Tag: tProys, Summary: "Quitar una referencia automática", Perm: authz.ProjectSettings, NoContent: true},
	"GET /api/v1/orgs/{org}/autolinks": {Tag: tOrgs, Summary: "Referencias automáticas de la organización", Perm: authz.OrgRead, List: true, Resp: autolinkJSON{}, Query: paged(),
		Desc: "Las que valen en todos sus proyectos; la de un proyecto con el mismo prefijo gana. Solo para quien es de la organización. Solo lectura: las cambian los dueños en la web."},
	"GET " + projectGroup + "/rules": {Tag: tProys, Summary: "Reglas de un proyecto", Perm: authz.ProjectRead, Resp: projectRulesJSON{},
		Desc: "Lo que pide la organización, lo que añade el proyecto y lo que rige (`effective`, lo más estricto). Con `require_review` no se entra directo al tronco: el cambio va como propuesta."},
	"GET /api/v1/orgs/{org}/unlinked-names": {Tag: tOrgs, Summary: "Nombres de jig sin vincular", Perm: authz.OrgRead, List: true, Resp: unlinkedNameJSON{}, Query: paged(),
		Desc: "Los nombres que aparecen en los troncos de la organización y todavía no están vinculados a una cuenta, con cuántos cambios, en qué proyectos y el último. Solo para una persona que la administra, con un token sin límite de proyectos. Sin lo traído de git. Vincular y quitar vínculos decide de quién es un cambio y se hace en la web con sesión."},
	"GET /api/v1/orgs/{org}/audit-streams": {Tag: tOrgs, Summary: "Estado del envío de la auditoría", Perm: authz.OrgRead, List: true, Resp: auditStreamJSON{}, Query: paged(),
		Desc: "Destinos a los que se envía la auditoría de la organización, con lo pendiente, lo descartado por pasar del máximo y el último error. Solo una persona dueña de la organización, con un token sin límite de proyectos. Sin claves; crear y cambiar destinos es de la web."},
	"GET /api/v1/orgs/{org}/projects": {Tag: tOrgs, Summary: "Proyectos de una organización", Public: true, Perm: authz.ProjectRead, List: true, Resp: projectJSON{}, Query: paged(), Desc: "Solo los que puedes leer."},
	"GET /api/v1/projects":            {Tag: tProys, Summary: "Proyectos que puedes leer", Public: true, Perm: authz.ProjectRead, List: true, Resp: projectJSON{}, Query: paged()},
	"POST /api/v1/orgs/{org}/projects": {Tag: tOrgs, Summary: "Registrar un proyecto", Perm: authz.OrgProjectCreate, Body: projectCreateIn{}, Resp: projectJSON{}, Status: 201,
		Desc: "Registra en la organización un proyecto de jig que ya existe en `jigd` (`jig_project`, por defecto igual a `slug`). Nace **privado**: la visibilidad la cambia una persona desde la web y no se acepta aquí. En una instalación de varias empresas solo lo hace su administrador. Quien lo registra queda como dueño si es una persona; un agente no recibe rol."},
	"GET " + projectGroup + "/access": {Tag: tProys, Summary: "Accesos directos de un proyecto", Perm: authz.ProjectSettings, List: true, Resp: accessJSON{}, Query: paged(),
		Desc: "Quién tiene qué rol en el proyecto, por acceso directo (personas, agentes y equipos). Solo lectura: dar, cambiar o quitar accesos, la visibilidad y el borrado son de personas con sesión en la web y no existen en la API."},
	"PATCH " + projectGroup:          {Tag: tProys, Summary: "Cambiar el nombre, la descripción o las secciones", Perm: authz.ProjectSettings, Body: projectPatchIn{}, Resp: projectJSON{}, Desc: "`name`, `description` y `sections` (`issues`, `wiki`, `discussions`); lo que no mandes se queda como estaba. Apagar una sección no borra nada: sus rutas responden 404 `section_off` hasta que se enciende. `sections` lo cambia una persona."},
	"GET " + projectGroup:            {Tag: tProys, Summary: "Un proyecto", Public: true, Perm: authz.ProjectRead, Resp: projectJSON{}, Desc: "Incluye tu rol efectivo y lo que tu token puede hacer aquí (`can`)."},
	"GET " + projectGroup + "/trunk": {Tag: tProys, Summary: "Estado del tronco", Public: true, Perm: authz.ProjectRead, Resp: trunkJSON{}, Desc: "La punta `@N`, el último `@verde`, si hay incidente y cuántos agentes trabajan. `status` resume en una palabra: `green`, `red` o `unverified`."},
	"GET " + projectGroup + "/changes": {Tag: tTronco, Summary: "Cambios del tronco", Public: true, Perm: authz.ProjectRead, List: true, Resp: changeJSON{},
		Query: paged(
			Param{Name: "agent", In: "query", Type: "string", Desc: "Solo los de ese agente."},
			Param{Name: "kind", In: "query", Type: "string", Enum: []string{"land", "revert", "import"}, Desc: "Solo ese tipo de cambio."},
			Param{Name: "label", In: "query", Type: "string", Desc: "Etiquetas separadas por comas; el cambio debe llevarlas todas."},
			Param{Name: "path", In: "query", Type: "string", Desc: "Solo los que tocaron ese archivo o algo dentro de esa carpeta (ruta exacta). Una carpeta que ya no existe se escribe acabada en `/`. Con el índice atrasado, una carpeta responde 503 `index_pending`."},
			Param{Name: "since", In: "query", Type: "string", Desc: "Solo desde entonces: hace `2h`, `3d`…, o una fecha `AAAA-MM-DD` (UTC)."},
			Param{Name: "until", In: "query", Type: "string", Desc: "Solo hasta entonces, con los mismos formatos; una fecha entra entera."},
			Param{Name: "human", In: "query", Type: "string", Desc: "Solo los de esa persona, tal como sale en `human`."},
			Param{Name: "review", In: "query", Type: "string", Enum: []string{"sin-revisar", "con-reparos", "revisado", "reparos-resueltos"}, Desc: "Solo los que están en ese estado de revisión."}),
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
	"POST " + projectGroup + "/reverts": {Tag: tTronco, Summary: "Revertir varios cambios", Perm: authz.ProjectLand, Body: revertManyIn{}, Resp: revertManyOut{},
		Desc: "Revierte varios `@N` de principal (`changes`: «@12 @15 @20..@23», hasta 20), uno a uno y del más nuevo al más viejo; `motive` es obligatorio y el mismo para todos. Con `dry_run: true` no escribe: de cada cambio dice su `state`, sus archivos, los posteriores que tocan lo mismo (`later`), los choques seguros (`conflicts`) y las rutas de las que no se puede saber hasta revertir otros del lote (`unknown`); `blocker` dice por qué no se podría confirmar. Sin `dry_run`, 409 `batch_blocked` si hay un choque seguro y 409 `preview_changed` si mandas un `seen` que ya no vale: en los dos casos no se escribe nada. Si uno falla a mitad, la respuesta es 200 y `changes` dice cuáles quedaron `reverted`, cuál `failed` y cuáles `not_tried`; repetir el envío no revierte dos veces."},
	"GET " + projectGroup + "/changes/{tx}/graft": {Tag: tTronco, Summary: "Troncos a los que llevar un cambio", Perm: authz.ProjectLand, Resp: graftTargetsOut{},
		Desc: "Los troncos abiertos a los que se puede llevar `@tx` con el `graft` de jig: las versiones que salen de cada uno y si ya lo traen (`as` es el @K de ese tronco; `born_from`, el @N de principal del que nació cuando ya lo incluía). `versions_without_trunk` son las versiones que no lo traen y no tienen tronco abierto."},
	"POST " + projectGroup + "/changes/{tx}/graft": {Tag: tTronco, Summary: "Llevar un cambio a otro tronco", Perm: authz.ProjectLand, Body: graftIn{}, Resp: graftOut{},
		Desc: "Lleva `@tx` de principal al tronco `trunk` (`jig graft`), sin lo que entró antes ni después. `motive` es obligatorio (una línea) y queda en la historia para siempre. Con `dry_run: true` no escribe: responde `clean` y, si choca, `conflicts` y en `next` las órdenes para resolverlo desde una máquina. Si choca de verdad, 409 `conflict` con lo mismo en `error.details` y no entra nada; si el tronco ya tiene ese contenido, 409 `nothing_to_graft`. Repetirlo no lo aplica dos veces: `already` con el `tx` que ya lo trajo, o con la aprobación que ya espera. Una zona protegida lo retiene: `pending_approval`; la aprobación es del tronco de destino (`approval`) y se decide con `POST …/approvals/{id}/approve?trunk=…`. Con un horario o un freno que no deje entrar ahora, 403 `cannot_land_now`. La cabecera `Idempotency-Key` identifica el envío."},
	"POST " + projectGroup + "/commits": {Tag: tTronco, Summary: "Escribir archivos", Perm: authz.ProjectPropose, Body: commitIn{}, Resp: commitOut{}, Status: 201,
		Desc: "Crea, cambia y borra varios archivos como **un solo cambio**, sin clonar. `base_tx` (obligatorio) es el @N en el que leíste el tronco; `motive`, una línea con el porqué; `notes`, lo largo. Cada archivo de `files` lleva `path` y uno de `content` (texto UTF-8), `content_base64` o `delete: true`; `executable: true` lo marca como ejecutable (sin ella, el que ya existe conserva su modo). No admite otros campos: la autoría es la del titular del token.\n\nCon `project.land` (y sin revisión exigida) entra al tronco: `tx`. Si no, con `project.propose`, queda como propuesta: `proposal`. Si una zona protegida lo retiene, 202 con `pending_approval`. Todo o nada: si algún archivo cambió después de `base_tx`, 409 `conflict` con los archivos en `error.details.conflicts` y no se escribe nada.\n\nHasta 200 archivos y 8 MiB de contenido (12 MiB de cuerpo); en una propuesta, 1 MiB por archivo. No escribe `jig.toml`, `.git` ni `.jig`, ni crea nada dentro de `node_modules`, `target`, `dist` o `.venv` (borrar ahí sí). Un archivo que parece guardar secretos da 422 `possible_secret` hasta que su ruta vaya en `allow_secrets`. 30 envíos cada 10 minutos por cuenta (429). La cabecera `Idempotency-Key` identifica el envío: repetido con el mismo cuerpo, contesta lo de la primera vez."},
	"PUT " + projectGroup + "/changes/{tx}/description": {Tag: tConv, Summary: "Escribir la descripción", Perm: authz.ProjectLand, Body: textIn{}, Resp: descriptionOut{},
		Desc: "La descripción larga (markdown) que jighub agrega al `@N`; el motivo de jig no se toca."},
	"GET " + projectGroup + "/changes/{tx}/comments": {Tag: tConv, Summary: "Conversación de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: threadJSON{}, Query: paged(pThreadID),
		Desc: "Hilos de comentarios, incluidos los de línea del diff (con su `anchor`)."},
	"POST " + projectGroup + "/changes/{tx}/comments": {Tag: tConv, Summary: "Comentar", Perm: authz.ProjectComment, Body: commentIn{}, Resp: threadJSON{}, Status: 201,
		Desc: "Sin `thread_id` ni `path` abre un hilo; con `thread_id` responde; con `path`, `side` (`old` o `new`) y `line` comenta esa línea del diff. Con `start`, además, comenta el rango `start`–`line` (del mismo lado, seguido en el diff y de 200 líneas como máximo)."},
	"PATCH " + projectGroup + "/changes/{tx}/comments/{id}":   {Tag: tConv, Summary: "Editar tu comentario de un cambio", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{}, Desc: "Solo un comentario que escribiste tú (403 si es de otra persona); la descripción va por el PATCH de arriba. El texto anterior queda en el historial."},
	"PUT " + projectGroup + "/changes/{tx}/labels/{label}":    {Tag: tConv, Summary: "Poner una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"DELETE " + projectGroup + "/changes/{tx}/labels/{label}": {Tag: tConv, Summary: "Quitar una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"GET " + projectGroup + "/changes/{tx}/reviews":           {Tag: tConv, Summary: "Revisiones de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: reviewJSON{}, Query: paged()},
	"POST " + projectGroup + "/changes/{tx}/reviews": {Tag: tConv, Summary: "Revisar un cambio", Perm: authz.ProjectLand, Body: reviewIn{}, Resp: idOut{}, Status: 201,
		Desc: "`state` es `ok` (revisado) o `concern` (con reparos; el texto es obligatorio). La revisión es posterior al land: jighub no frena el tronco. El `ok` lo da otra persona: 403 `own_change` si quien llama escribió el cambio o puso algo en él, o es su agente o la persona responsable del agente que lo escribió. `body` se guarda en jighub; en la historia del proyecto, en la ficha del @N, quedan solo el nombre, el resultado y un enlace."},
	"POST " + projectGroup + "/reviews/{id}/resolve": {Tag: tConv, Summary: "Resolver un reparo", Perm: authz.ProjectLand, Body: resolveIn{}, NoContent: true,
		Desc: "Un agente solo cierra los reparos que puso él, también si tiene `project.land` (403 `forbidden`). En los demás contesta «corregido en @N» con `POST …/changes/{tx}/comments`: eso avisa a quien puso cada reparo abierto."},
	"GET " + projectGroup + "/secrets": {Tag: tCodigo, Summary: "Claves filtradas", Perm: authz.ProjectLand, List: true, Resp: secretJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Enum: []string{"open", "false_positive", "rotated"}, Desc: "Solo las que están en ese estado."}),
		Desc:  "Claves y contraseñas encontradas en el tronco y su historia, las abiertas primero. Nunca llevan el valor: tipo, archivo, línea, `@N` y como mucho una pista. No basta con que el proyecto sea público."},
	"GET " + projectGroup + "/secrets/settings": {Tag: tCodigo, Summary: "Ajustes de las claves filtradas", Perm: authz.ProjectLand, Resp: secretSettingsJSON{}},
	"PUT " + projectGroup + "/secrets/settings": {Tag: tCodigo, Summary: "Cambiar los ajustes de las claves filtradas", Perm: authz.ProjectSettings, Body: secretSettingsIn{}, Resp: secretSettingsJSON{},
		Desc: "`hold` retiene lo que jighub hace entrar (web, sugerencias y propuestas), no lo que entra directo con jig. Solo personas."},
	"PUT " + projectGroup + "/secrets/{id}/state": {Tag: tCodigo, Summary: "Marcar una clave filtrada", Perm: authz.ProjectSettings, Body: secretStateIn{}, Resp: secretJSON{},
		Desc: "`rotated` (ya se cambió donde se usa), `false_positive` (no era una clave) u `open`. Solo personas."},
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
	"GET " + projectGroup + "/blame": {Tag: tCodigo, Summary: "Autoría línea a línea", Public: true, Perm: authz.ProjectRead, Resp: blameJSON{},
		Query: []Param{pRef, pPath, {Name: "skip_formatting", In: "query", Type: "boolean", Desc: "Con `true`, salta los cambios de solo formato listados en `.jighub/autoria-ignorar` (la punta del tronco)."}},
		Desc:  "Cada tramo dice qué cambio escribió esas líneas, qué agente (con su modelo y la persona detrás) y por qué (el motivo). Con `skip_formatting`, una línea de un cambio listado pasa a quien había escrito lo que dice: el tramo lleva entonces `skipped` (el cambio saltado) y la respuesta, `skipped_changes`; lo que el cambio escribió de nuevo sigue siendo suyo."},
	"GET " + projectGroup + "/line-history": {Tag: tCodigo, Summary: "Historia de un tramo de líneas", Public: true, Perm: authz.ProjectRead, Resp: lineHistoryJSON{},
		Query: []Param{pRef, pPath, {Name: "lines", In: "query", Type: "string", Required: true, Desc: "Una línea (`12`) o un tramo (`12-30`) del archivo tal como está en `ref`, de 1000 líneas como mucho."}},
		Desc:  "Por qué cambios pasó ese tramo, del más nuevo al más viejo, cada uno con agente, motivo y su trozo de diff; sigue al archivo por sus renombres. `stop` dice por qué se dejó de mirar y, si queda historia, `next` trae los `ref`, `path` y `lines` de la petición siguiente. Las claves reconocidas salen tapadas."},
	"GET " + projectGroup + "/text-history": {Tag: tCodigo, Summary: "Quién añadió o quitó un texto", Public: true, Perm: authz.ProjectRead, Resp: textHistoryJSON{},
		Query: []Param{pRef, pPath, {Name: "q", In: "query", Type: "string", Required: true, Desc: "Texto exacto de una línea, de 3 caracteres a 200 bytes; distingue mayúsculas."},
			{Name: "regex", In: "query", Type: "boolean", Desc: "`q` es una expresión regular RE2 que se busca en cada línea (distingue mayúsculas)."}},
		Desc: "Los cambios en los que cambió el número de veces que sale el texto en algún archivo (`git log -S`), del más nuevo al más viejo, desde `ref` hacia atrás; `path` acota a una carpeta o archivo, aunque ya no exista. Mira 200 cambios como mucho por petición: si `stop` es `more`, `next` trae los `ref` y `path` de la siguiente. Las claves reconocidas salen tapadas y no se pueden buscar."},
	"GET " + projectGroup + "/path-authors": {Tag: tCodigo, Summary: "Quién ha trabajado en un archivo o carpeta", Public: true, Perm: authz.ProjectRead, Resp: pathAuthorsJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "El archivo o la carpeta."}},
		Desc:  "Los agentes, con la persona de detrás, que más cambios hicieron entre los 1.000 más nuevos que tocaron la ruta (hasta 10), sin contar importaciones. 503 `index_pending` si el índice de rutas aún no está."},
	"GET " + projectGroup + "/symbols": {Tag: tCodigo, Summary: "Buscar símbolos por nombre", Public: true, Perm: authz.ProjectRead, Resp: symbolSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "El nombre o parte de él (hasta 100 caracteres)."}, pRef,
			{Name: "match", In: "query", Type: "string", Enum: []string{"contains", "prefix"}, Desc: "`contains` (por defecto) o `prefix`."},
			{Name: "kind", In: "query", Type: "string", Desc: "Solo ese tipo: `func`, `method`, `class`, `struct`, `interface`, `type`, `const`…"},
			{Name: "lang", In: "query", Type: "string", Desc: "Solo ese lenguaje: `go`, `typescript`, `javascript`, `python`, `rust`…"}, pLimit},
		Desc: "Funciones, métodos y tipos definidos en el `@N`. `index` dice cuántos archivos faltan por indexar (`pending`), cuáles quedan fuera por el tope del proyecto (`over`), cuáles no se indexan (`skipped`) y cuáles solo en parte (`truncated`). Sin token comparte la cola de la búsqueda de texto y puede contestar 503 con `Retry-After`."},
	"GET " + projectGroup + "/symbols/outline": {Tag: tCodigo, Summary: "Esquema de un archivo", Public: true, Perm: authz.ProjectRead, Resp: symbolOutlineJSON{}, Query: []Param{pPath, pRef},
		Desc: "Los símbolos de un archivo por orden de aparición, con su línea y su firma: sirve para leer solo el trozo que interesa."},
	"GET " + projectGroup + "/symbols/definition": {Tag: tCodigo, Summary: "Definiciones y usos de un nombre", Public: true, Perm: authz.ProjectRead, Resp: symbolDefinitionJSON{},
		Query: []Param{{Name: "name", In: "query", Type: "string", Required: true, Desc: "El identificador tal como se escribe."}, {Name: "path", In: "query", Type: "string", Desc: "El archivo desde el que preguntas: ordena las candidatas y los usos por cercanía."}, pRef,
			{Name: "references", In: "query", Type: "boolean", Desc: "`false` omite los usos."}},
		Desc: "`candidates` son todas las definiciones con ese nombre (se compara el nombre, no los tipos: con más de una, cualquiera puede ser). Cada una trae `last_change`: el `@N` más reciente que escribió alguna de sus líneas, con agente y motivo; `whole_file: true` si solo se sabe el último cambio del archivo."},
	"GET /api/v1/search/code": {Tag: tCodigo, Summary: "Buscar texto en el código de todos los proyectos", Perm: authz.ProjectRead, Resp: codeSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "Texto o expresión regular, con los filtros `org:`, `proyecto:organización/nombre`, `ruta:`, `-ruta:`, `lenguaje:` y `agente:` (el del último cambio del archivo)."},
			{Name: "regex", In: "query", Type: "boolean", Desc: "El texto es una expresión regular RE2."},
			{Name: "case", In: "query", Type: "boolean", Desc: "Distinguir mayúsculas."},
			{Name: "word", In: "query", Type: "boolean", Desc: "Solo palabras completas (para buscar quién usa un nombre)."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Solo proyectos que el token puede leer; los demás no se miran ni se cuentan. Gasta como la búsqueda de un proyecto, repartido entre ellos, así que puede no llegar a todo: `stopped` dice por qué, `unsearched` cuáles no se miraron y `next` desde dónde seguir (como mucho 50 proyectos por petición). De cada proyecto van hasta 5 archivos, en el último `@N` con índice (`tx`)."},
	"GET /api/v1/search/uses": {Tag: tCodigo, Summary: "Quién usa una función o un tipo desde otros proyectos", Perm: authz.ProjectRead, Resp: symbolUsesJSON{},
		Query: []Param{{Name: "project", In: "query", Type: "string", Required: true, Desc: "El proyecto donde se define, `organización/nombre`."},
			{Name: "name", In: "query", Type: "string", Required: true, Desc: "El identificador."},
			{Name: "path", In: "query", Type: "string", Desc: "Archivo donde se define; hace falta si el nombre se define en varios."},
			{Name: "line", In: "query", Type: "integer", Desc: "Línea de la definición, si en el archivo hay más de una con ese nombre."},
			{Name: "org", In: "query", Type: "string", Desc: "Mirar solo los proyectos de esa organización."},
			{Name: "in", In: "query", Type: "string", Desc: "Mirar solo ese proyecto, `organización/nombre`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Solo mira y solo cuenta proyectos que el token puede leer. No compila ni ejecuta nada: lee manifiestos e importaciones de Go, TypeScript, JavaScript, Python y Rust. `certainty: sure` exige dependencia declarada e importación del módulo que publica el nombre; en lo demás es `possible` y `why` dice qué falta. `note` explica por qué no se buscó (no exportado, `package main`, lenguaje no analizado). Gasta el hueco y la cuota de una búsqueda; como mucho 50 proyectos por petición, 40 archivos de cada uno y 10 con usos (`next`, `stopped`, `unsearched`)."},
	"GET /api/v1/search/changes": {Tag: tTronco, Summary: "Buscar en los motivos de los cambios de todos los proyectos", Perm: authz.ProjectRead, Resp: changeSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "Palabras y «frases» del motivo, la tarea o las notas largas y `-palabra`, con los filtros `org:`, `proyecto:organización/nombre`, `agente:`, `-agente:`, `persona:`, `-persona:`, `tarea:`, `tipo:cambio|reversión|importación`, `desde:AAAA-MM-DD`, `hasta:AAAA-MM-DD` y, con `proyecto:`, `antes:@N`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Solo proyectos que el token puede leer; los demás no se miran ni se cuentan. Solo el tronco principal. De cada proyecto van hasta 10 cambios (50 si se pide con `proyecto:`) entre sus últimos 20.000 `@N`; si quedan más antiguos, `older` dice desde dónde seguir. Como mucho 50 proyectos y 5 segundos por petición (`next`, `stopped`, `unsearched`). Gasta un hueco y la cuota de una búsqueda."},
	"GET /api/v1/issues": {Tag: tIssues, Summary: "Buscar issues en todos los proyectos", Public: true, Perm: authz.ProjectRead, List: true, Resp: globalIssueJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Misma sintaxis que la de un proyecto (varios valores con coma, `-` para excluir, `creado:`/`actualizado:`/`cerrado:` con rangos), más `proyecto:<slug>`, `org:<slug>` y `menciona:<persona>`; `yo` es quien llama (pide cuenta o token). Por defecto `is:open`."}),
		Desc:  "Solo los issues de proyectos que quien llama puede leer; sin token, los de proyectos públicos. Cada issue trae `org` y `project`. La cabecera `X-Total-Count` trae cuántos cumplen la búsqueda; no hay tope: siguiendo `next_cursor` se llega a todos."},
	"GET " + projectGroup + "/issues": {Tag: tIssues, Summary: "Issues", Public: true, Perm: authz.ProjectRead, List: true, Resp: issueJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Búsqueda con la sintaxis de la web (`is:open`, `tipo:error`, `etiqueta:…`, `sort:…`). `tipo:` vale para la clase (`issue`, `pregunta`, `idea`) y para los tipos de la organización; `tipo:ninguno`, sin tipo. `etiqueta:a,b` (una de ellas), `autor:a,b`, `asignado:a,b`; `-etiqueta:`, `-autor:`, `-asignado:`, `-hito:`; `creado:`, `actualizado:` y `cerrado:` con `AAAA-MM-DD`, `>`, `>=`, `<`, `<=` o `A..B` (UTC); `comenta:`, `participa:`; `no:etiqueta|responsable|hito`; `orden:creado|actualizado|comentarios`. Hasta 20 valores por calificador. Por defecto `is:open`."}),
		Desc:  "La cabecera `X-Total-Count` trae cuántos cumplen la búsqueda; no hay tope: siguiendo `next_cursor` se llega a todos."},
	"POST " + projectGroup + "/issues": {Tag: tIssues, Summary: "Abrir un issue", Perm: authz.ProjectComment, Body: issueNewIn{}, Resp: issueJSON{}, Status: 201,
		Desc: "`type` (tipo de issue de la organización, por nombre) pide `project.land`; el que fija la plantilla se pone siempre. Etiquetas, responsables e hito solo se aplican con `project.land`; los de la plantilla se ponen siempre, salvo que quien puede clasificar mande `labels` o `assignees`, que los reemplazan. Con `template` valen las reglas del formulario de la web: `fields` por id (422 `invalid_fields`) y, sin formulario, `body`. Si el proyecto no admite issues en blanco y falta `template`, 422 `template_required`."},
	"GET " + projectGroup + "/issue-templates": {Tag: tIssues, Summary: "Plantillas de issue", Public: true, Perm: authz.ProjectRead, Resp: issueCatalogJSON{},
		Desc: "Las del proyecto (`.jighub/ISSUE_TEMPLATE/`) o las de fábrica, con los campos de cada formulario. `blank_enabled: false` quiere decir que solo se abre con `template`."},
	"GET " + projectGroup + "/issue-types": {Tag: tIssues, Summary: "Tipos de issue", Perm: authz.ProjectLand, List: true, Resp: issueTypeJSON{}, Query: paged(),
		Desc: "Los tipos de la organización del proyecto (nombre y color). Se leen en `type` de cada issue y se ponen con `PATCH` (`type`; vacío lo quita). Se definen en la web."},
	"GET " + projectGroup + "/issues/{number}":   {Tag: tIssues, Summary: "Un issue", Public: true, Perm: authz.ProjectRead, Resp: issueJSON{}, Query: []Param{pLimit, pThreadCursor}, Desc: "Con la descripción, el hilo y los lands enlazados; un land de otro proyecto trae `project`, o `hidden: true` (sin agente ni motivo) si quien llama no puede leer ese proyecto. `closed_by_project` dice de qué proyecto fue el land que lo cerró y `moved_to`, a dónde se transfirió. Con token, `subscription` dice si quien llama sigue el issue (`subscribed`), lo silenció (`muted`) o no tiene nada."},
	"PATCH " + projectGroup + "/issues/{number}": {Tag: tIssues, Summary: "Cambiar un issue", Perm: authz.ProjectComment, Body: issueIn{}, Resp: issueJSON{}, Desc: "Cerrar o editar lo propio pide `project.comment`; lo demás, `project.land`. Con `text_version` (la del detalle), si el título o el texto ya son otros contesta 409 `text_changed` y no cambia nada. `add_labels`, `remove_labels`, `add_assignees` y `remove_assignees` ponen y quitan sin reemplazar la lista. `pinned` fija (hasta 3 abiertos por proyecto; el cuarto responde 409 `conflict`) o desfija el issue arriba de la lista. Una cuenta bloqueada en el proyecto no edita ni cierra, tampoco con un rol."},
	"GET " + projectGroup + "/queue": {Tag: tIssues, Summary: "La cola de trabajo para agentes", Perm: authz.ProjectRead, List: true, Resp: queueItemJSON{}, Query: paged(),
		Desc: "Solo para miembros del proyecto. Lo tomado primero y lo libre en el orden en que se reparte: prioridad y, entre iguales, lo que lleva más tiempo. `agent` es quién lo tiene y `waiting`, por qué uno libre no se reparte."},
	"POST " + projectGroup + "/queue/next": {Tag: tIssues, Summary: "Tomar el siguiente issue de la cola", Perm: authz.ProjectComment, Body: queueTakeIn{}, Resp: queueTakenJSON{},
		Desc: "Asigna el siguiente issue al agente por 2 horas y devuelve su encargo (`brief`); dos llamadas nunca reciben el mismo. Con `taken: false` no hay ninguno que puedas tomar. Pide ser miembro. Un token de persona dice `agent` (su `JIG_AGENT`); 422 `invalid_agent` si es el nombre de otra cuenta. Hasta 3 a la vez por agente, 10 por responsable y 30 por proyecto: 409 `queue_limit`."},
	"PUT " + projectGroup + "/issues/{number}/queue": {Tag: tIssues, Summary: "Poner un issue en la cola", Perm: authz.ProjectLand, Body: queuePutIn{}, NoContent: true,
		Desc: "Solo una persona (un token de agente recibe 403). Repetirlo cambia la prioridad y da por visto el texto actual. Si el título o la descripción cambian después, el issue no se reparte hasta volver a ponerlo."},
	"DELETE " + projectGroup + "/issues/{number}/queue": {Tag: tIssues, Summary: "Sacar un issue de la cola", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Solo una persona. Si lo tenía un agente por la cola, se le quita la asignación. Cerrar un issue también lo saca."},
	"POST " + projectGroup + "/issues/{number}/queue/renew": {Tag: tIssues, Summary: "Renovar el plazo de un issue tomado", Perm: authz.ProjectComment, Body: queueTakeIn{}, Resp: queueRenewedJSON{},
		Desc: "Otras 2 horas desde ahora. Solo quien lo tomó, con el mismo token y el mismo nombre: si no, o si ya caducó, 409 `not_holder`."},
	"POST " + projectGroup + "/issues/{number}/queue/release": {Tag: tIssues, Summary: "Soltar un issue tomado", Perm: authz.ProjectComment, Body: queueReleaseIn{}, NoContent: true,
		Desc: "Vuelve a la cola con `reason` (1 a 200 caracteres) y no se le vuelve a dar a ese agente. Sueltan quien lo tomó, su responsable o una persona que gestiona issues (`project.land`, sin `agent`)."},
	"GET " + projectGroup + "/questions": {Tag: tIssues, Summary: "Preguntas de los agentes", Perm: authz.ProjectRead, List: true, Resp: questionJSON{},
		Query: paged(Param{Name: "agent", In: "query", Type: "string", Desc: "Solo las de ese agente."}),
		Desc:  "Solo para miembros del proyecto. Lo que espera primero; después, lo cerrado más reciente (hasta 150 en total)."},
	"POST " + projectGroup + "/questions": {Tag: tIssues, Summary: "Preguntar a una persona", Perm: authz.ProjectComment, Body: questionIn{}, Resp: questionJSON{}, Status: 201,
		Desc: "La hace un agente: pide ser miembro y un token de persona dice `agent` (su `JIG_AGENT`). Avisa a quien responde por él. Caduca a las 72 horas. Con `blocked` y el `issue` que tiene tomado de la cola, el plazo de ese issue se alarga mientras espera. Hasta 5 esperando por agente, 20 por responsable y 100 por proyecto: 409 `question_limit`. Responde una persona en la web: no hay ruta para responder."},
	"GET " + projectGroup + "/questions/{id}": {Tag: tIssues, Summary: "Una pregunta y su respuesta", Perm: authz.ProjectRead, Resp: questionJSON{},
		Desc: "Para recoger la respuesta: mientras `state` sea `waiting`, vuelve a pedirla pasados `retry_after_seconds`. `answered_by` es la persona que respondió. Solo para miembros."},
	"DELETE " + projectGroup + "/questions/{id}": {Tag: tIssues, Summary: "Retirar una pregunta", Perm: authz.ProjectComment, NoContent: true,
		Query: []Param{{Name: "agent", In: "query", Type: "string", Desc: "El nombre con que preguntaste; con un token de agente sobra."}},
		Desc:  "Solo quien la hizo. Si ya no espera respuesta, 409 `conflict`."},
	"POST " + projectGroup + "/issue-images": {Tag: tIssues, Summary: "Subir una imagen para un issue", Perm: authz.ProjectComment, Body: issueImageIn{}, Resp: issueImageJSON{}, Status: 201,
		Desc: "Solo si la instalación lo tiene activado. JPG, PNG, WebP o GIF de hasta 4 MB en `content_base64`; se recodifica sin metadatos. Se publica al escribir `markdown` en la descripción o en un comentario de un issue de este proyecto con la misma cuenta (como mucho 10 por texto); si no, se borra en un día. 60 por persona y hora, sumando sus agentes; cuenta en el espacio de quien la sube."},
	"GET " + projectGroup + "/issue-images/{id}": {Tag: tIssues, Summary: "Descargar una imagen de un issue", Perm: authz.ProjectRead, Public: true, Download: "image/*",
		Desc: "La que un texto nombra como `-/imagen/{id}`, a quien puede leer ese texto; sin publicar, solo a quien la subió."},
	"POST " + projectGroup + "/issues/{number}/comments":       {Tag: tIssues, Summary: "Comentar un issue", Perm: authz.ProjectComment, Body: textIn{}, Resp: commentJSON{}, Status: 201},
	"PATCH " + projectGroup + "/issues/{number}/comments/{id}": {Tag: tIssues, Summary: "Editar tu comentario de un issue", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{}, Desc: "Solo un comentario que escribiste tú (403 si es de otra persona); la descripción va por el PATCH de arriba. El texto anterior queda en el historial. Con el issue bloqueado contesta 403 `locked`."},
	"POST " + projectGroup + "/issues/{number}/tasks/{task}/sub-issue": {Tag: tIssues, Summary: "Convertir una casilla de la descripción en sub-issue", Perm: authz.ProjectComment, Body: taskConvertIn{}, Resp: issueJSON{}, Status: 201,
		Desc: "`{task}` es el número de la casilla (desde 1, en orden de aparición). Abre un sub-issue con su texto y deja `#N` delante de la casilla. Pide poder reescribir la descripción (quien lo abrió o `project.land`) y abrir issues. `text_version` es la del detalle: si el título o el texto ya son otros, `409 text_changed`."},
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
	"GET " + projectGroup + "/milestones": {Tag: tIssues, Summary: "Hitos", Public: true, Perm: authz.ProjectRead, List: true, Resp: milestoneJSON{}, Query: paged()},
	"GET " + projectGroup + "/milestones/{id}": {Tag: tIssues, Summary: "Un hito con sus issues", Public: true, Perm: authz.ProjectRead, Resp: milestoneDetailJSON{},
		Query: []Param{{Name: "state", In: "query", Type: "string", Desc: "`open` (por defecto) o `closed`."}, {Name: "page", In: "query", Type: "integer", Desc: "De 30 en 30, desde 1."}},
		Desc:  "`issues` trae una página: las abiertas en el orden puesto a mano en la web, las cerradas de la más reciente a la más antigua. `chart` son hasta 60 días con el total y las cerradas acumuladas de las issues que hoy tiene el hito."},
	"POST " + projectGroup + "/milestones":        {Tag: tIssues, Summary: "Crear un hito", Perm: authz.ProjectLand, Body: milestoneIn{}, Resp: milestoneJSON{}, Status: 201},
	"PATCH " + projectGroup + "/milestones/{id}":  {Tag: tIssues, Summary: "Cambiar un hito", Perm: authz.ProjectLand, Body: milestoneIn{}, Resp: milestoneJSON{}},
	"DELETE " + projectGroup + "/milestones/{id}": {Tag: tIssues, Summary: "Borrar un hito", Perm: authz.ProjectLand, NoContent: true},
	"GET " + projectGroup + "/labels":             {Tag: tLabels, Summary: "Etiquetas del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: labelFullJSON{}, Query: paged()},
	"POST " + projectGroup + "/labels":            {Tag: tLabels, Summary: "Crear una etiqueta", Perm: authz.ProjectSettings, Body: labelIn{}, Resp: labelFullJSON{}, Status: 201, Desc: "`color` son seis cifras hexadecimales."},
	"PATCH " + projectGroup + "/labels/{label}":   {Tag: tLabels, Summary: "Cambiar una etiqueta", Perm: authz.ProjectSettings, Body: labelIn{}, Resp: labelFullJSON{}, Desc: "Las del juego de la organización responden 403: se cambian en la web."},
	"DELETE " + projectGroup + "/labels/{label}":  {Tag: tLabels, Summary: "Borrar una etiqueta", Perm: authz.ProjectSettings, NoContent: true, Desc: "Las del juego de la organización responden 403: se quitan en la web."},
	"POST " + projectGroup + "/labels/defaults": {Tag: tLabels, Summary: "Añadir las que falten del juego de la organización", Perm: authz.ProjectSettings, Resp: labelsAddedJSON{},
		Desc: "Crea como etiquetas del proyecto las del juego por omisión de la organización cuyo nombre no tenga. No cambia ni borra ninguna; sin juego propio, no hace nada."},
	"POST " + projectGroup + "/labels/{label}/merge": {Tag: tLabels, Summary: "Fusionar una etiqueta en otra", Perm: authz.ProjectSettings, Body: labelMergeIn{}, Resp: labelMergeJSON{},
		Desc: "Todo lo que lleva `{label}` pasa a `into` y `{label}` se borra. **No se deshace.** Pide `confirm_uses` igual al `uses` actual: sin él responde 422 y si ya es otro, 409 `conflict`; en los dos casos `error.details` trae el recuento y no cambia nada. Las etiquetas de la organización no se fusionan (422)."},
	"GET " + projectGroup + "/proposals": {Tag: tProps, Summary: "Propuestas", Public: true, Perm: authz.ProjectRead, List: true, Resp: propJSON{}, Query: paged(Param{Name: "state", In: "query", Type: "string", Desc: "`open` (por defecto), `merged`, `closed` o `all`."}, Param{Name: "author", In: "query", Type: "string", Desc: "Solo las de esa cuenta."}, Param{Name: "q", In: "query", Type: "string", Desc: "Búsqueda con la sintaxis de la web (`etiqueta:…`, `autor:…`, `orden:comentadas`, texto libre). `state` y `author` mandan sobre lo mismo en `q`: para buscar con `is:…` manda `state=all`."})},
	"GET /api/v1/proposals": {Tag: tProps, Summary: "Propuestas de todos tus proyectos", Public: true, Perm: authz.ProjectRead, List: true, Resp: globalPropJSON{},
		Query: paged(Param{Name: "ver", In: "query", Type: "string", Desc: "`pedidas` (te pidieron revisarlas y no has comentado), `revisar` (abiertas de otras personas donde puedes unir), `mias` (tuyas y de tus agentes) o `todas` (por defecto). Salvo `todas`, piden token."},
			Param{Name: "state", In: "query", Type: "string", Desc: "`open` (por defecto), `merged` o `closed`."}),
		Desc: "Solo proyectos que quien llama puede leer; sin token, los públicos. Las movidas más recientemente primero. Cada propuesta trae `org` y `project`."},
	"POST " + projectGroup + "/proposals":         {Tag: tProps, Summary: "Proponer un cambio", Perm: authz.ProjectPropose, Body: propIn{}, Resp: propJSON{}, Status: 201, Desc: "El cuerpo va con `Content-Type: application/json`; con otro tipo, o sin él, contesta 415 sin leerlo. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (422 `invalid`). Con `template` (una de las de `contributing`) y sin `body`, la descripción es el texto de esa plantilla; el `body` que se mande no se toca. Una que no existe: 422 `unknown_template`."},
	"GET " + projectGroup + "/proposals/{number}": {Tag: tProps, Summary: "Una propuesta", Public: true, Perm: authz.ProjectRead, Resp: propJSON{}},
	"GET " + projectGroup + "/proposals/{number}/diff": {Tag: tProps, Summary: "Diff entero de una propuesta", Public: true, Perm: authz.ProjectRead, Resp: propDiffJSON{},
		Desc: "El diff unificado de la versión actual contra `base_tx`, el mismo que la web descarga en `.diff`. `omitted` nombra los archivos cuyo contenido no va (binarios o demasiado grandes). Si se borró la copia guardada, 410 `gone`."},
	"PATCH " + projectGroup + "/proposals/{number}":                   {Tag: tProps, Summary: "Cambiar el título o la descripción", Perm: authz.ProjectComment, Body: propPatchIn{}, Resp: propJSON{}, Desc: "Sin subir una versión; vale en una propuesta cerrada. Lo hace quien la propuso o quien puede unir. Con `text_version` (la del detalle), si el título o el texto ya son otros contesta 409 `text_changed` y no cambia nada. Con la conversación bloqueada, o ya unida, sin `project.land` contesta 403 `locked`."},
	"PUT " + projectGroup + "/proposals/{number}/labels/{label}":      {Tag: tProps, Summary: "Poner una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"DELETE " + projectGroup + "/proposals/{number}/labels/{label}":   {Tag: tProps, Summary: "Quitar una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"POST " + projectGroup + "/proposals/{number}/versions":           {Tag: tProps, Summary: "Subir una versión nueva", Perm: authz.ProjectPropose, Body: propVersionIn{}, Resp: propJSON{}, Desc: "El cuerpo va con `Content-Type: application/json`; con otro tipo, o sin él, contesta 415 sin leerlo. `version` es obligatoria: la de la propuesta de la que partiste. Si ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se sube nada. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (422 `invalid`)."},
	"POST " + projectGroup + "/proposals/{number}/close":              {Tag: tProps, Summary: "Cerrar una propuesta", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/reopen":             {Tag: tProps, Summary: "Reabrir una propuesta cerrada", Perm: authz.ProjectPropose, Resp: propJSON{}, Desc: "Quien puede unir reabre cualquiera. Quien la propuso (o responde por el agente) reabre la suya si la cerró ese mismo lado o se cerró por inactividad, y conserva acceso, no está bloqueado y tiene cupo; si no, 403 con el motivo."},
	"POST " + projectGroup + "/proposals/{number}/ready":              {Tag: tProps, Summary: "Marcar un borrador como listo para revisar", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/draft":              {Tag: tProps, Summary: "Devolver una propuesta a borrador", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/merge":              {Tag: tProps, Summary: "Unir una propuesta", Perm: authz.ProjectLand, Body: mergeIn{}, Resp: mergeOut{}, Desc: "`version` es obligatoria: la que revisaste. Si la propuesta ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se une nada. `title` es el título que revisaste: si ya es otro, o si no lo mandas y quien no puede unir lo cambió después de esa versión, 409 `title_changed`. Cierra SOLO los issues que mandes en `close_fixes`, de los que piden el título y la descripción (`fixes #N`) y puedes cerrar; sin la lista no cierra ninguno. El detalle de la propuesta los enseña en `fixes` antes de unir; la respuesta dice cuáles se cierran y, en `fixes_note`, por qué no los demás."},
	"POST " + projectGroup + "/proposals/{number}/auto-merge":         {Tag: tProps, Summary: "Unir una propuesta cuando pase la verificación", Perm: authz.ProjectLand, Body: mergeIn{}, Resp: autoMergeOut{}, Desc: "Deja pedida la unión de la versión `version`: se une sola, a nombre de quien la pide y con el alcance de su token, cuando su verificación previa quede en verde. Comprueba lo mismo que unir. Se desactiva si hay versión nueva, pasa a borrador, se cierra, falla, hay choque o quien la pidió pierde el permiso o su token. Sin verificación previa, o con una aplicación conectada, contesta 422."},
	"DELETE " + projectGroup + "/proposals/{number}/auto-merge":       {Tag: tProps, Summary: "Cancelar la unión automática", Perm: authz.ProjectPropose, Resp: propJSON{}, Desc: "Pueden quien la pidió, quien propuso la propuesta y quien puede unir."},
	"GET " + projectGroup + "/proposals/{number}/reviewers":           {Tag: tProps, Summary: "A quién se le pidió revisar", Public: true, Perm: authz.ProjectRead, Resp: reviewersJSON{}, Desc: "La lista va vacía para quien no es miembro ni fue pedido."},
	"POST " + projectGroup + "/proposals/{number}/reviewers":          {Tag: tProps, Summary: "Pedir revisión", Perm: authz.ProjectComment, Body: reviewerIn{}, Resp: reviewersJSON{}, Desc: "Piden quien puede unir y quien la propuso si es miembro, y solo a quien puede unir (422 `invalid` si no, o si la cuenta no existe). Volver a pedirlo a quien ya comentó la deja pendiente otra vez. Con `user` = `organización/equipo` se pide a cada persona del equipo (y sus subequipos) que pueda unir, hasta el máximo; a sus agentes no. Los equipos solo los puede nombrar quien es de la organización."},
	"DELETE " + projectGroup + "/proposals/{number}/reviewers/{user}": {Tag: tProps, Summary: "Retirar una petición de revisión", Perm: authz.ProjectComment, Resp: reviewersJSON{}, Desc: "Un agente solo retira las peticiones que hizo él o que le hicieron a él (403 `forbidden`)."},
	"PUT " + projectGroup + "/proposals/{number}/subscription": {Tag: tProps, Summary: "Seguir o silenciar una propuesta", Perm: authz.ProjectRead, Body: subscriptionIn{}, Resp: subscriptionOut{},
		Desc: "`state`: `subscribed` (por defecto, también con cuerpo vacío), `muted` o `muted_all`. Quien la abre, comenta, es mencionado o recibe un pedido de revisión la sigue solo. Quien la sigue recibe en sus avisos los comentarios, las versiones nuevas y cuando se une o se cierra. `muted` calla eso y lo demás de la propuesta, pero no las menciones ni los pedidos de revisión; `muted_all` calla también esos. El detalle de la propuesta dice el estado de quien llama en `subscription`."},
	"DELETE " + projectGroup + "/proposals/{number}/subscription": {Tag: tProps, Summary: "Quitar el seguimiento o el silencio de una propuesta", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Vuelve a lo automático: no la sigue hasta que quien llama comente, la mencionen o le pidan revisarla. Es idempotente."},
	"GET " + projectGroup + "/proposals/{number}/comments": {Tag: tProps, Summary: "Conversación de una propuesta", Public: true, Perm: authz.ProjectRead, List: true, Resp: threadJSON{}, Query: paged(pThreadID),
		Desc: "Hilos de comentarios, incluidos los de línea (en su `anchor`, `tx` es la versión de la propuesta)."},
	"POST " + projectGroup + "/proposals/{number}/comments": {Tag: tProps, Summary: "Comentar una propuesta", Perm: authz.ProjectComment, Body: commentIn{}, Resp: commentJSON{}, Status: 201,
		Desc: "Sin `thread_id` ni `path` abre un hilo; con `thread_id` responde; con `path`, `side` y `line` comenta esa línea, y con `start` el rango `start`–`line` (200 líneas como máximo)."},
	"PATCH " + projectGroup + "/proposals/{number}/comments/{id}": {Tag: tProps, Summary: "Editar tu comentario de una propuesta", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{}, Desc: "Solo un comentario que escribiste tú (403 si es de otra persona); la descripción va por el PATCH de arriba. El texto anterior queda en el historial. Con la conversación bloqueada contesta 403 `locked`."},
	"PUT " + projectGroup + "/proposals/{number}/comments/{id}/resolved": {Tag: tProps, Summary: "Resolver un hilo", Perm: authz.ProjectComment, NoContent: true,
		Desc: "`{id}` es el del hilo (el de la lista de comentarios). Lo que resuelve cuenta para «exigir conversaciones resueltas». Un agente solo resuelve los hilos que abrió él (403). Con la conversación bloqueada, 403 `locked`."},
	"DELETE " + projectGroup + "/proposals/{number}/comments/{id}/resolved": {Tag: tProps, Summary: "Reabrir un hilo", Perm: authz.ProjectComment, NoContent: true,
		Desc: "Las mismas reglas que al resolverlo."},
	"GET " + projectGroup + "/packages":                                       {Tag: tPkgs, Summary: "Paquetes del proyecto", Public: true, Perm: authz.PackageRead, List: true, Resp: packageJSON{}, Query: paged()},
	"GET /api/v1/orgs/{org}/packages":                                         {Tag: tPkgs, Summary: "Paquetes de la organización", Public: true, Desc: "Solo los de proyectos que puedes leer.", List: true, Resp: packageJSON{}, Query: paged()},
	"GET " + projectGroup + "/packages/{format}/{name}":                       {Tag: tPkgs, Summary: "Un paquete con sus versiones", Public: true, Perm: authz.PackageRead, Resp: packageDetailJSON{}},
	"PATCH " + projectGroup + "/packages/{format}/{name}":                     {Tag: tPkgs, Summary: "Cuántas versiones conservar", Perm: authz.ProjectSettings, Body: packagePatch{}, Resp: packageDetailJSON{}, Desc: "`keep_versions` a 0 las conserva todas. Las que sobren se retiran para siempre."},
	"DELETE " + projectGroup + "/packages/{format}/{name}/versions/{version}": {Tag: tPkgs, Summary: "Retirar una versión", Perm: authz.PackagePublish, NoContent: true, Desc: "Pide además ser quien mantiene. Borra el archivo; el número no se puede volver a usar."},
	"PUT " + projectGroup + "/packages/{format}/{name}/tags/{label}":          {Tag: tPkgs, Summary: "Poner una etiqueta", Perm: authz.PackagePublish, Body: packageTagIn{}, NoContent: true},
	"DELETE " + projectGroup + "/packages/{format}/{name}/tags/{label}":       {Tag: tPkgs, Summary: "Quitar una etiqueta", Perm: authz.PackagePublish, NoContent: true},
	"GET " + projectGroup + "/releases":                                       {Tag: tVers, Summary: "Versiones", Public: true, Perm: authz.ProjectRead, List: true, Resp: releaseJSON{}, Query: paged()},
	"POST " + projectGroup + "/releases":                                      {Tag: tVers, Summary: "Crear una versión", Perm: authz.ProjectLand, Body: relIn{}, Resp: releaseJSON{}, Status: 201, Desc: "Un borrador, o publicada de una vez si `publish` es `true`. Al publicarla se crea el marcador fijo de su etiqueta y sale el evento `release.published`."},
	"POST " + projectGroup + "/releases/generate-notes":                       {Tag: tVers, Summary: "Generar las notas de una versión", Perm: authz.ProjectLand, Body: relNotesIn{}, Resp: relNotesJSON{}, Desc: "Devuelve un borrador en markdown con lo que entró desde la versión publicada anterior (o desde `previous_tag`): propuestas unidas, issues cerrados, cambios sueltos y autores, agrupados por etiqueta según `release-note-settings`. No guarda nada. Solo nombra cosas de este proyecto que ve cualquiera que lo lea. `truncated` avisa de que no cupo todo."},
	"GET " + projectGroup + "/releases/latest":                                {Tag: tVers, Summary: "Última versión publicada", Public: true, Perm: authz.ProjectRead, Resp: releaseJSON{}},
	"GET " + projectGroup + "/releases/{tag}":                                 {Tag: tVers, Summary: "Una versión", Public: true, Perm: authz.ProjectRead, Resp: releaseJSON{}},
	"PATCH " + projectGroup + "/releases/{tag}":                               {Tag: tVers, Summary: "Cambiar el título, las notas o si es preliminar", Perm: authz.ProjectLand, Body: relPatchIn{}, Resp: releaseJSON{}, Desc: "En una versión publicada con un nombre protegido solo puede quien mantiene; con un token, además tiene que llevar `project.settings`."},
	"DELETE " + projectGroup + "/releases/{tag}":                              {Tag: tVers, Summary: "Borrar un borrador", Perm: authz.ProjectLand, NoContent: true, Desc: "Solo los borradores: una versión publicada no se borra."},
	"POST " + projectGroup + "/releases/{tag}/publish":                        {Tag: tVers, Summary: "Publicar un borrador", Perm: authz.ProjectLand, Resp: releaseJSON{}},
	"POST " + projectGroup + "/releases/{tag}/assets/{name}": {Tag: tVers, Summary: "Subir un adjunto a una versión", Perm: authz.ProjectLand, Upload: "application/octet-stream", Resp: assetJSON{}, Status: 201,
		Query: []Param{{Name: "replace", In: "query", Type: "boolean", Desc: "Con `true`, cambia el adjunto que ya tenga ese nombre. El viejo se sigue bajando hasta que el nuevo está entero."}},
		Desc:  "El cuerpo es el archivo, con `Content-Type: application/octet-stream`. `{name}` es el nombre con el que se baja. Hasta 256 MiB por archivo, 1 GiB y 100 archivos por versión. En una versión publicada con un nombre protegido solo puede quien mantiene; con un token, además tiene que llevar `project.settings`."},
	"DELETE " + projectGroup + "/releases/{tag}/assets/{name}": {Tag: tVers, Summary: "Borrar un adjunto de una versión", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Solo lo subido por alguien: los `tar.gz` y `zip` que genera jighub no se borran. Las mismas reglas de nombres protegidos que al subir."},
	"GET " + projectGroup + "/markers":               {Tag: tVers, Summary: "Marcadores del tronco", Public: true, Perm: authz.ProjectRead, List: true, Resp: markerJSON{}, Query: paged(pTrunk), Desc: "Sin `trunk`, los de `principal`; con `trunk=nombre`, los de ese tronco."},
	"POST " + projectGroup + "/markers":              {Tag: tVers, Summary: "Crear un marcador", Perm: authz.ProjectLand, Body: markerIn{}, Resp: markerJSON{}, Status: 201, Query: []Param{pTrunk}, Desc: "`kind` es `fixed` (como una tag de git, no se mueve) o `moving`; `reason` es obligatorio y queda en la historia del proyecto para siempre. Con `trunk=nombre` se crea en ese tronco."},
	"POST " + projectGroup + "/markers/{name}/move":  {Tag: tVers, Summary: "Mover un marcador móvil", Perm: authz.ProjectLand, Body: markerIn{}, Resp: markerJSON{}, Desc: "`tx` y `reason` son obligatorios; `reason` queda en la historia del proyecto para siempre."},
	"DELETE " + projectGroup + "/markers/{name}":     {Tag: tVers, Summary: "Borrar un marcador", Perm: authz.ProjectLand, NoContent: true, Query: []Param{{Name: "reason", In: "query", Type: "string", Required: true, Desc: "Por qué se borra. Queda en la historia del proyecto para siempre."}}},
	"GET " + projectGroup + "/release-note-settings": {Tag: tVers, Summary: "Cómo se agrupan las notas de versión", Public: true, Perm: authz.ProjectRead, Resp: relNoteSettingsJSON{}, Desc: "Las secciones por etiqueta, en orden, y las etiquetas que dejan un cambio fuera de las notas generadas. `default` avisa de que las secciones son las de omisión."},
	"PUT " + projectGroup + "/release-note-settings": {Tag: tVers, Summary: "Cambiar cómo se agrupan las notas de versión", Perm: authz.ProjectSettings, Body: relNoteSettingsIn{}, Resp: relNoteSettingsJSON{}, Desc: "Sustituye las dos listas (hasta 20 secciones, 20 etiquetas por sección y 20 de exclusión). Sin secciones se usan las de omisión. Un cambio entra en la primera sección que le toque; lo demás va a «Otros»."},
	"GET " + projectGroup + "/protected-markers":     {Tag: tVers, Summary: "Marcadores protegidos", Public: true, Perm: authz.ProjectRead, Resp: protectedMarkersJSON{}, Desc: "Los patrones de nombre que solo quien mantiene puede crear, mover o borrar, también al publicar una versión; de la ya publicada, solo quien mantiene cambia el título, las notas y los adjuntos."},
	"PUT " + projectGroup + "/protected-markers":     {Tag: tVers, Summary: "Cambiar los marcadores protegidos", Perm: authz.ProjectSettings, Body: protectedMarkersJSON{}, Resp: protectedMarkersJSON{}, Desc: "Sustituye la lista entera (hasta 20 patrones; `*` vale por cualquier tramo, por ejemplo `v*`). Una lista vacía quita la protección."},
	"GET " + projectGroup + "/trunks":                {Tag: tTroncs, Summary: "Troncos del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: trunkItemJSON{}, Query: paged(), Desc: "Lo que da jig de cada tronco (propósito, origen, punta, verde, incidente, quién lo creó, cierre) más cuántos cambios le faltan por injertar (`ahead`), los injertos que salieron y entraron, y el aviso de cierre por inactividad (`closes_at`). `open` y `max` son el cupo del proyecto (`[trunks] max` en jig.toml)."},
	"POST " + projectGroup + "/trunks":               {Tag: tTroncs, Summary: "Crear un tronco", Perm: authz.ProjectLand, Body: trunkIn{}, Resp: trunkItemJSON{}, Status: 201, Desc: "`origin` es `tronco@N` o `@N` (vacío: la punta de `principal`). Con el máximo de troncos abiertos o el cupo por responsable alcanzados responde 429 `trunk_limit`; un nombre ya usado, 409. `purpose` queda en la historia del proyecto para siempre."},
	"POST " + projectGroup + "/trunks/{name}/close":  {Tag: tTroncs, Summary: "Cerrar un tronco", Perm: authz.ProjectLand, Body: trunkCloseIn{}, Resp: trunkItemJSON{}, Desc: "Un tronco cerrado queda de solo lectura y no se reabre. `grafted_to` anota dónde terminó el trabajo; `reason`, el motivo, que queda en la historia del proyecto para siempre. Un nombre con barra (`propuesta/3`) se escribe con `%2F`."},
	"GET " + projectGroup + "/swarm": {Tag: tVivo, Summary: "Enjambre", Public: true, Perm: authz.ProjectRead, Resp: swarmJSON{},
		Desc: "Las carpetas de trabajo de los agentes: quién, en qué tarea, sobre qué `@N` y qué archivos lleva sin entrar."},
	"GET " + projectGroup + "/verification": {Tag: tVivo, Summary: "Verificación", Public: true, Perm: authz.ProjectRead, Resp: verifyJSON{},
		Desc: "El `@verde`, el incidente abierto con sus sospechosos, la última corrida y las reversiones recientes."},
	"GET " + projectGroup + "/stats": {Tag: tVivo, Summary: "Estadísticas de los cambios", Public: true, Perm: authz.ProjectRead, Resp: statsJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "7, 30 (por defecto) o 90, contando hoy (días UTC)."}},
		Desc:  "Cambios que entraron en el rango, cuántos quedaron en verde o se revirtieron, la mediana hasta el verde y los choques; en total, por agente, por persona y por carpeta, en orden alfabético (no es una clasificación). `green` y `pending` son `null` sin corridas en verde anotadas. `people` y `clashes` solo para miembros del proyecto. `truncated`: había más cambios de los que se cuentan (10 000). Puede llevar hasta un minuto de retraso."},
	"GET " + projectGroup + "/traffic": {Tag: tProys, Summary: "Tráfico del proyecto", Perm: authz.ProjectSettings, Resp: trafficJSON{},
		Desc: "Visitas a las páginas web del proyecto en los últimos 14 días (UTC): por día, las páginas más vistas y los dominios desde los que llegan. No cuenta la API, los robots ni los clones de jig. `visitors` es aproximado. Sin el permiso de ajustes responde 404, como un proyecto que no existe."},
	"GET " + projectGroup + "/verification/runs": {Tag: tVivo, Summary: "Corridas del verificador", Public: true, Perm: authz.ProjectRead, List: true, Resp: runJSON{}, Query: paged()},
	"GET " + projectGroup + "/approvals": {Tag: tVivo, Summary: "Aprobaciones de zona", Perm: authz.ProjectRead, List: true, Resp: approvalJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Enum: []string{"pending", "approved", "landed", "rejected", "blocked"}, Desc: "Solo ese estado."},
			Param{Name: "trunk", In: "query", Type: "string", Desc: "Solo las de ese tronco (también uno cerrado; `principal` incluido)."}),
		Desc: "Los cambios retenidos por una zona de jig y en qué quedaron: los de principal y los de los demás troncos abiertos. jig numera las aprobaciones por tronco, así que fuera de principal cada una trae `trunk` y para decidirla se manda el mismo."},
	"POST " + projectGroup + "/approvals/{id}/approve": {Tag: tVivo, Summary: "Aprobar un cambio retenido", Perm: authz.ProjectApprove, Resp: decisionJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "Tronco de la aprobación, si no es principal."}},
		Desc:  "Solo una **persona** (un token de agente recibe 403) que no sea quien escribió el cambio ni responda en persona por el agente que lo escribió (`own_change`); de un agente de una organización deciden sus dueños y los mantenedores del proyecto. Repetirlo no cambia nada (`already: true`); si ya se rechazó, 409 `already_decided`. Queda quién decidió en jig y en la auditoría."},
	"POST " + projectGroup + "/approvals/{id}/reject": {Tag: tVivo, Summary: "Rechazar un cambio retenido", Perm: authz.ProjectApprove, Body: rejectIn{}, Resp: decisionJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "Tronco de la aprobación, si no es principal."}},
		Desc:  "Las mismas reglas que aprobar. `reason` es obligatorio y queda en la historia del proyecto para siempre; el agente recupera su cambio con `jig reclaim`."},
	"GET " + projectGroup + "/events": {Tag: tVivo, Summary: "Eventos del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: eventJSON{},
		Query: paged(Param{Name: "start", In: "query", Type: "string", Enum: []string{"now"}, Desc: "Sin `cursor`: `now` no devuelve nada y da el cursor de este momento, para recoger solo lo que pase después."}),
		Desc:  "Los tipos de un webhook, para quien no puede recibirlos (un bot en la máquina de una persona) y sondea. Va del más viejo al más nuevo y `next_cursor` **siempre** viene (aunque la página esté vacía): guárdalo y vuelve a llamar con él. Los de issues, comentarios, propuestas, versiones, checks y verificador traen en `data` solo números e identificadores, sin títulos ni cuerpos: el texto se pide por su ruta. Los eventos no vencen; los de algo que ya no puedes leer no salen."},
	"GET " + projectGroup + "/trash": {Tag: tProys, Summary: "Comentarios borrados sin eliminar", Perm: authz.ProjectSettings, List: true, Resp: trashJSON{}, Query: paged(),
		Desc: "Sin el texto: dónde estaba, quién lo borró, cuándo y cuánto ocupa. `purge_at` solo viene si la instalación elimina lo borrado. Eliminar antes va solo por la web."},
	"GET /api/v1/webhook-event-types":   {Tag: tHooks, Summary: "Tipos de evento", Public: true, Resp: webhookTypesOut{}, Desc: "Los tipos que puede recibir un webhook, con los campos de `data` de cada uno."},
	"GET " + projectGroup + "/webhooks": {Tag: tHooks, Summary: "Webhooks del proyecto", Perm: authz.ProjectSettings, List: true, Resp: webhookJSON{}, Query: paged()},
	"POST " + projectGroup + "/webhooks": {Tag: tHooks, Summary: "Crear un webhook", Perm: authz.ProjectSettings, Body: webhookIn{}, Resp: webhookJSON{}, Status: 201,
		Desc: "La respuesta trae el `secret` de firma **una sola vez**. Con `format` `slack`, `discord`, `teams` (un flujo de Workflows de Microsoft Teams) o `telegram` y sin `events`, recibe solo excepciones (rojo, incidentes, reversiones, reparos y aprobaciones). `labels` (opcional, hasta 10 nombres de etiquetas del proyecto, sin distinguir mayúsculas) limita los eventos de cambios, issues y propuestas a los que lleven alguna de ellas. La `url` es un secreto: ninguna respuesta la devuelve entera, solo el esquema y la máquina (`https://host/…`). Con `telegram` no va `url`: se mandan `token` (el que da @BotFather; se guarda cifrado y ninguna respuesta lo devuelve) y `chat_id` (número del chat o `@canal`). `body_template` (opcional, solo con `format` `json`) es la plantilla del cuerpo: JSON con marcadores `{{data.title}}`, hasta 4096 bytes y 50 marcadores."},
	"POST " + projectGroup + "/webhooks/template-preview": {Tag: tHooks, Summary: "Vista previa de una plantilla", Perm: authz.ProjectSettings, Body: webhookPreviewIn{}, Resp: webhookPreviewOut{},
		Desc: "Rellena `body_template` con un evento de muestra inventado (`event`, por omisión `land.created`) y devuelve el cuerpo que saldría. No envía ni guarda nada. 422 si la plantilla no vale."},
	"GET " + projectGroup + "/webhooks/{id}":                       {Tag: tHooks, Summary: "Un webhook", Perm: authz.ProjectSettings, Resp: webhookJSON{}},
	"PATCH " + projectGroup + "/webhooks/{id}":                     {Tag: tHooks, Summary: "Cambiar un webhook", Perm: authz.ProjectSettings, Body: webhookIn{}, Resp: webhookJSON{}, Desc: "`active: true` reanuda un webhook pausado por fallos. `labels: []` quita el filtro por etiqueta. `body_template: \"\"` quita la plantilla; para pasar a un formato de chat hay que quitarla. Sin `url` (o con la tapada que devuelve la API) se conserva la que había; en `telegram`, sin `token` se conserva el que había."},
	"DELETE " + projectGroup + "/webhooks/{id}":                    {Tag: tHooks, Summary: "Borrar un webhook", Perm: authz.ProjectSettings, NoContent: true},
	"POST " + projectGroup + "/webhooks/{id}/rotate-secret":        {Tag: tHooks, Summary: "Rotar el secreto", Perm: authz.ProjectSettings, Resp: webhookJSON{}, Desc: "El secreto anterior deja de valer ya."},
	"POST " + projectGroup + "/webhooks/{id}/ping":                 {Tag: tHooks, Summary: "Enviar una prueba", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Status: 202},
	"GET " + projectGroup + "/webhooks/{id}/deliveries":            {Tag: tHooks, Summary: "Historial de entregas", Perm: authz.ProjectSettings, List: true, Resp: deliveryJSON{}, Query: paged(), Desc: "Las de los últimos 30 días, de la más nueva a la más vieja."},
	"GET " + projectGroup + "/webhooks/{id}/deliveries/{delivery}": {Tag: tHooks, Summary: "Una entrega", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Desc: "Con el cuerpo enviado, el extracto de la respuesta y cada intento."},
	"POST " + projectGroup + "/webhooks/{id}/deliveries/{delivery}/redeliver": {Tag: tHooks, Summary: "Reenviar una entrega", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Status: 202,
		Desc: "Crea una entrega nueva con el mismo evento (mismo `Jighub-Event-Id`), también si el webhook está pausado."},
	"GET " + projectGroup + "/automations": {Tag: tAutos, Summary: "Reglas del proyecto", Perm: authz.ProjectSettings, List: true, Resp: automationJSON{}, Query: paged()},
	"POST " + projectGroup + "/automations": {Tag: tAutos, Summary: "Crear una regla", Perm: authz.ProjectSettings, Body: automationIn{}, Resp: automationJSON{}, Status: 201,
		Desc: "Parejas admitidas: `labeled` con `assign` o `move`; `closed` con `archive`; `stale` con `notify`. Además de `project.settings`, piden `project.read`; `assign`, `project.land`; `move` y `archive`, `org.project.create`. La regla actúa a nombre de quien la crea; creada con un token, queda limitada a lo que ese token alcanza y se apaga si el token se revoca o vence. Hasta 20 por proyecto; 30 acciones por hora y regla y 100 por proyecto."},
	"GET " + projectGroup + "/automations/preview": {Tag: tAutos, Summary: "A qué afectaría una regla", Perm: authz.ProjectSettings, Resp: automationPreviewJSON{},
		Desc: "No guarda nada. Pide los mismos permisos que crear la regla. `labeled` enseña los abiertos que hoy llevan la etiqueta y `closed` los cerrados en los últimos 30 días: al crear la regla, esas dos solo cuentan lo que pase después.",
		Query: []Param{
			{Name: "trigger", In: "query", Type: "string", Required: true, Enum: []string{"labeled", "closed", "stale"}},
			{Name: "action", In: "query", Type: "string", Required: true, Enum: []string{"assign", "move", "archive", "notify"}},
			{Name: "label", In: "query", Type: "string", Desc: "Con `labeled`."},
			{Name: "days", In: "query", Type: "integer", Desc: "Con `stale`: de 1 a 365."},
			{Name: "assignee", In: "query", Type: "string", Desc: "Con `assign`."},
			{Name: "board", In: "query", Type: "integer", Desc: "Con `move` y `archive`: número del tablero."},
			{Name: "field", In: "query", Type: "string", Desc: "Con `move`: campo de selección."},
			{Name: "option", In: "query", Type: "string", Desc: "Con `move`: opción del campo."},
		}},
	"GET " + projectGroup + "/automations/runs": {Tag: tAutos, Summary: "Lo que hicieron las reglas", Perm: authz.ProjectSettings, List: true, Resp: automationRunJSON{}, Query: paged(), Desc: "Las 200 más recientes. El registro dura 90 días."},
	"PATCH " + projectGroup + "/automations/{id}": {Tag: tAutos, Summary: "Pausar o encender una regla", Perm: authz.ProjectSettings, Body: automationPatchIn{}, Resp: automationJSON{},
		Desc: "Encenderla la deja a tu nombre, pide los mismos permisos que crearla (con `assign`, también `project.land`) y, con un token, la limita a ese token. Vuelve a contar desde ahora. Si ya estaba encendida no cambia nada."},
	"DELETE " + projectGroup + "/automations/{id}": {Tag: tAutos, Summary: "Borrar una regla", Perm: authz.ProjectSettings, NoContent: true, Desc: "Lo que la regla hizo se queda en el registro."},
	"GET " + projectGroup + "/recurring-issues":    {Tag: tAutos, Summary: "Issues que se repiten", Perm: authz.ProjectSettings, List: true, Resp: recurringJSON{}, Query: paged()},
	"POST " + projectGroup + "/recurring-issues": {Tag: tAutos, Summary: "Crear un issue que se repite", Perm: authz.ProjectSettings, Body: recurringIn{}, Resp: recurringJSON{}, Status: 201,
		Desc: "Cada semana (`every: week`, `weekday` 0 domingo a 6 sábado) o cada mes (`every: month`, `day` 1 a 31; en un mes más corto, el último día), a la `hour` en UTC. El texto va en `body` o sale de la plantilla `template`. Además de `project.settings` pide `project.comment`, y con `labels`, `assignees` o `type`, `project.land`. El issue lo abre quien crea la repetición; creada con un token, queda limitada a él. Hasta 20 por proyecto."},
	"PATCH " + projectGroup + "/recurring-issues/{id}": {Tag: tAutos, Summary: "Pausar o encender una repetición", Perm: authz.ProjectSettings, Body: automationPatchIn{}, Resp: recurringJSON{},
		Desc: "Encenderla la deja a tu nombre y la próxima fecha es la siguiente desde ahora: no recupera las saltadas."},
	"DELETE " + projectGroup + "/recurring-issues/{id}": {Tag: tAutos, Summary: "Borrar una repetición", Perm: authz.ProjectSettings, NoContent: true, Desc: "Los issues que creó se quedan."},
	"GET /api/v1/openapi.json":                          {Tag: tRef, Summary: "Esta especificación", Public: true, Desc: "OpenAPI 3.1 en JSON."},
}

var pathParamDocs = map[string]string{
	"org": "Identificador de la organización.", "project": "Identificador del proyecto dentro de la organización.",
	"tx": "Número de cambio (`12` o `@12`).", "number": "Número del issue o de la propuesta.", "id": "Identificador.",
	"label": "Nombre de la etiqueta.", "name": "Nombre del marcador, del check o del paquete (sin la organización); el del check va escapado en la ruta (`ci/build` es `ci%2Fbuild`).", "delivery": "Identificador de la entrega.",
	"format": "Formato del paquete: `npm` o `generic`.", "version": "Número de versión del paquete.",
	"handle": "Nombre de usuario.", "client": "Identificador de cliente de la aplicación.",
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
		op := Op{Method: method, Path: path, Tag: d.Tag, Summary: d.Summary, Desc: d.Desc, Perm: d.Perm, Public: d.Public, Status: d.Status, NoContent: d.NoContent, Immutable: d.Immutable, Documented: documented, Upload: d.Upload, Download: d.Download}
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
			file := func(kind string) map[string]any {
				return map[string]any{kind: map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}
			}
			if op.Upload != "" {
				oa["requestBody"] = map[string]any{"required": true, "content": file(op.Upload)}
			}
			if op.Upload != "" || op.Download != "" {
				oa["x-binary"] = true
			}
			resps := map[string]any{}
			ok := map[string]any{"description": "Correcto."}
			if op.Download != "" {
				ok["content"] = file(op.Download)
			} else if op.NoContent {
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
