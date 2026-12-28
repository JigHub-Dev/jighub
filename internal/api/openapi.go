package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/antesdesubir"
	"jighub/internal/authz"
	"jighub/internal/celdas"
	"jighub/internal/contexto"
	"jighub/internal/conv"
	"jighub/internal/copiarorg"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/releases"
	"jighub/internal/resumenrev"
	"jighub/internal/tokens"
	"jighub/internal/trunks"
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
	Page     bool // respuesta de una lista: data y next_cursor, más lo que la ruta añada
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
	Accepted     *Schema // cuerpo del 202 de una ruta que además puede contestar otra cosa
	Immutable    bool
	Documented   bool
	Upload       string // tipo del archivo que se sube como cuerpo
	Download     string // tipo del archivo que se baja
	repeat       repeatKind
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
	// Clashes son los nombres de componente que reclaman dos tipos distintos: uno quedaría descrito con los campos del otro.
	// sdkgen se niega a generar con alguno; se arregla en compNames.
	Clashes []string
}

type opDoc struct {
	Tag, Summary, Desc string
	Perm               authz.Action
	Public             bool
	Query              []Param
	Body               any
	Resp               any
	List               bool // la respuesta es una página de Resp
	Page               any  // con List: la página entera, cuando lleva algo más que data y next_cursor
	Accepted           any  // cuerpo del 202, cuando la ruta puede contestarlo además de lo normal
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
	Proposal        propJSON `json:"proposal"`
	Tx              uint64   `json:"tx"`
	PendingApproval bool     `json:"pending_approval"`
	// Warnings son los avisos de [scan] de lo que se unió: ruta y regla, nunca el valor.
	Warnings []string `json:"warnings,omitempty"`
	// Zones y Next van con pending_approval: qué zona lo retiene y qué hacer.
	Zones []string   `json:"zones,omitempty"`
	Next  string     `json:"next,omitempty"`
	Fixes []mergeFix `json:"fixes"` // los `fixes #N` del texto; `closes` false: quedan solo enlazados
	// FixesNote dice por qué algún issue de `fixes` (o de `close_fixes`) no se cierra.
	FixesNote string `json:"fixes_note,omitempty"`
}

// ticketPageJSON es la página de la búsqueda de issues: `hint` va cuando la primera página sale vacía y el texto parece un
// filtro de otra plataforma.
type ticketPageJSON struct {
	Page[ticketJSON]
	Hint string `json:"hint,omitempty"`
}

// notificationPageJSON solo documenta las dos formas de «Avisos»: la lista o, con `summary=true`, cuánto hay sin leer.
type notificationPageJSON struct {
	Data       []notificationJSON `json:"data,omitempty"`
	NextCursor *string            `json:"next_cursor,omitempty"`
	Total      int                `json:"total,omitempty"`
	ByType     map[string]int     `json:"by_type,omitempty"`
	ByProject  map[string]int     `json:"by_project,omitempty"`
	Truncated  bool               `json:"truncated,omitempty"`
}

// alsoFields suma al esquema de un tipo los campos de la otra forma que contesta la misma ruta, todos opcionales: con
// `cells=true`, un diff es la comparación por celdas.
var alsoFields = map[reflect.Type]reflect.Type{
	reflect.TypeOf(diffJSON{}):       reflect.TypeOf(cellsJSON{}),
	reflect.TypeOf(comparisonJSON{}): reflect.TypeOf(cellsJSON{}),
	reflect.TypeOf(propDiffJSON{}):   reflect.TypeOf(cellsJSON{}),
}

type webhookTypesOut struct {
	Data []webhookTypeJSON `json:"data"`
}

var (
	pLimit    = Param{Name: "limit", In: "query", Type: "integer", Desc: "Cuántos elementos por página: de 1 a 100 (30 por defecto)."}
	pCursor   = Param{Name: "cursor", In: "query", Type: "string", Desc: "Cursor opaco de la página siguiente, tal como vino en `next_cursor`."}
	pRef      = Param{Name: "ref", In: "query", Type: "string", Desc: "Qué versión leer: `tip` (la punta, por defecto) o un número de cambio (`12` o `@12`). Con un número fijo la respuesta es inmutable."}
	pRefNamed = Param{Name: "ref", In: "query", Type: "string", Desc: "Qué versión leer: `tip` (la punta, por defecto), un número de cambio (`12` o `@12`) o un marcador (`verde`, `produccion`)."}
	pPath     = Param{Name: "path", In: "query", Type: "string", Desc: "Ruta relativa dentro del proyecto, sin `..` ni barra inicial."}
	pTrunk    = Param{Name: "trunk", In: "query", Type: "string", Desc: "El tronco sobre el que se lee o se escribe (`principal` si falta). Los nombres salen de `GET …/trunks`."}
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
	{"Paquetes", "Lo que un proyecto publica para instalar (npm, Cargo, PyPI, contenedores y archivos). Publicar e instalar van por los registros `/registry/…` y, los contenedores, `/v2/`."},
	{"Troncos", "Los troncos de un proyecto: el principal, los de mantenimiento y los de propuestas."},
	{"Verificación y enjambre", "El verde, los incidentes, las reversiones, las aprobaciones de zona y las carpetas de trabajo de los agentes."},
	{"Webhooks", "Recibe los eventos de un proyecto en tu servidor. Los de una organización entera se manejan desde la web."},
	{"Automatizaciones", "Reglas sin código sobre issues: al etiquetar, al cerrar o tras días sin actividad."},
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
	"GET /api/v1/instance/accounts": {Tag: tCuenta, Summary: "Accesos de la instalación", Perm: authz.InstanceManage, Resp: instanceAccountsJSON{},
		Query: []Param{{Name: "admins", In: "query", Type: "boolean", Desc: "Solo quienes administran."},
			{Name: "without_2fa", In: "query", Type: "boolean", Desc: "Solo personas sin código de verificación ni passkey."},
			{Name: "inactive_days", In: "query", Type: "integer", Desc: "Solo quien lleva esos días sin actividad."}},
		Desc: "Cada cuenta de la instalación y con qué entra (código, passkeys, identidades externas, sesiones, tokens, última actividad), sin correos ni nombres completos. Hasta 2000; `total` y `truncated` dicen si hay más. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"GET /api/v1/instance/organizations": {Tag: tCuenta, Summary: "Organizaciones de la instalación", Perm: authz.InstanceManage, Resp: instanceOrgsJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Desc: "Solo las que contienen esto en el nombre."},
			{Name: "ownerless", In: "query", Type: "boolean", Desc: "Solo las que no tienen ningún dueño activo."}},
		Desc: "Cada organización con sus miembros, proyectos y dueños activos. Hasta 2000; `total` y `truncated` dicen si hay más. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"GET /api/v1/instance/registration": {Tag: tCuenta, Summary: "Quién puede crear una cuenta", Perm: authz.InstanceManage, Resp: RegistrationStatus{},
		Desc: "`effective` es lo que rige (`open`, `invite` o `closed`): `configured` (JIGHUB_SIGNUP) o lo más cerrado que haya puesto la administración (`closed_by_admin`), con los dominios de la configuración y los puestos en la web, las cuentas y altas del día y sus topes. Solo lectura; solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"GET /api/v1/instance/jobs": {Tag: tCuenta, Summary: "Trabajos de fondo de la instalación", Perm: authz.InstanceManage, Resp: instanceJobsJSON{}, Query: []Param{{Name: "kind", In: "query", Type: "string", Desc: "Solo los descartados de este tipo."}},
		Desc: "Cuántos trabajos hay sin terminar o descartados por cola y estado, y los últimos descartados (hasta 50; `kind` los acota a un tipo), sin argumentos ni texto del error. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"POST /api/v1/instance/jobs/retry": {Tag: tCuenta, Summary: "Reintentar trabajos descartados", Perm: authz.InstanceManage, Body: retryJobsIn{}, Resp: retryJobsJSON{},
		Desc: "Vuelve a poner en la cola los descartados del tipo `kind`, o todos si va vacío (hasta 500 por vez). `failed` cuenta los que no se pudieron, por ejemplo porque ya hay uno igual en la cola. Solo la persona que administra la instalación, con un token sin recortar que además lleve `instance.manage`."},
	"POST /api/v1/instance/mail-test": {Tag: tCuenta, Summary: "Mandarse un correo de prueba", Perm: authz.InstanceManage, Resp: mailTestJSON{},
		Desc: "Comprueba el servidor de correo de la instalación y manda un mensaje a la dirección de la cuenta del token, nunca a otra. `ok` es false si algo falla; `results` dice qué y cómo arreglarlo. 409 `no_email` si la cuenta no tiene correo. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones que además lleve `instance.manage`."},
	"GET /api/v1/instance/integrity": {Tag: tCuenta, Summary: "Integridad de la instalación", Perm: authz.InstanceManage, Resp: integrityJSON{},
		Desc: "Si están en jig los repositorios de los proyectos y en disco los adjuntos, descargas de versiones y paquetes que dice la base (presencia y tamaño; el contenido se compara en el servidor con `jighub admin integridad --sumas`). `ok`: nada perdido; `complete`: se revisó todo en el plazo. Cada problema lleva `id` y `problem` (`missing`, `size`, `unchecked`, `unlinked`, `in_doubt`, `extra`: sobra y es solo un aviso, con `id` vacío si no hay ninguno que dar), sin nombres. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"GET /api/v1/instance/support": {Tag: tCuenta, Summary: "Informe de soporte de la instalación", Perm: authz.InstanceManage, Resp: supportReportJSON{},
		Desc: "`report` es el mismo texto que `jighub admin diagnostico`: versión, ajustes, comprobaciones con su arreglo y colas, sin secretos, correos ni nombres de personas o proyectos; `filename`, el nombre con el que guardarlo. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"GET /api/v1/instance/health": {Tag: tCuenta, Summary: "Cómo va la instalación", Perm: authz.InstanceManage, Resp: instanceHealthJSON{},
		Desc: "Base de datos, jigd, cola, trabajos descartados, respaldos, disco, memoria, certificado y correo saliente, cada uno `bien`, `mal` o `sin_dato`, y por dónde llegan los avisos (`channels`; vacío: nadie). Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."},
	"GET /api/v1/user": {Tag: tCuenta, Summary: "Tu cuenta", Perm: authz.UserRead, Resp: userJSON{},
		Desc: "La cuenta del token, su responsable si es un agente, el propio token (permisos, proyectos y vencimiento) y tus organizaciones."},
	"GET /api/v1/user/limits": {Tag: tCuenta, Summary: "Tus topes de agente", Resp: agentLimitsJSON{},
		Desc: "Los topes que te puso quien responde por ti (cambios por hora y archivos por cambio) y si ahora estás parado y por qué. Solo lectura: se cambian en la web. Con `jig land` directo, van en el permiso del agente y también los hace cumplir jig; un tope nuevo vale al renovarse, en 5 minutos como mucho. Si el token no es de un agente, todo a cero."},
	"GET /api/v1/user/notifications": {Tag: tCuenta, Summary: "Tus notificaciones", Perm: authz.UserRead, List: true, Resp: notificationJSON{}, Page: notificationPageJSON{},
		Query: paged(Param{Name: "done", In: "query", Type: "boolean", Desc: "`true` incluye las ya hechas."}, Param{Name: "unread", In: "query", Type: "boolean", Desc: "`true` da solo las no leídas (`state` `nueva`)."}, Param{Name: "snoozed", In: "query", Type: "boolean", Desc: "`true` incluye las pospuestas (con `snoozed_until`); por defecto no salen hasta que vencen."},
			Param{Name: "saved", In: "query", Type: "boolean", Desc: "`true` da solo «Guardados», entero (también lo pospuesto)."},
			Param{Name: "type", In: "query", Type: "string", Desc: "Solo los avisos de ese tipo, como las pestañas de «Avisos».", Enum: noticeTypeKeys()},
			Param{Name: "project", In: "query", Type: "string", Desc: "Solo un proyecto, como `organización/proyecto`."},
			Param{Name: "summary", In: "query", Type: "boolean", Desc: "`true`: en vez de la lista, cuánto está sin leer: `total`, `by_type`, `by_project` y `truncated` si hay más de lo que se cuenta."}),
		Desc: "La bandeja «Avisos», las más recientes primero y lo hecho al final: menciones y respuestas de la conversación, incidentes, reversiones, aprobaciones pendientes y resúmenes por tarea. El `id` es texto: un número en los avisos de jighub y un uuid en las menciones. Una mención no trae el título de una discusión, y su `state` es `nueva` o `hecha` (leída). `project` es `organización/proyecto` y falta si el aviso no es de un proyecto. Un token limitado a proyectos u organizaciones (o de una aplicación que una organización no aprobó) solo recibe los de proyectos que alcanza."},
	"GET /api/v1/user/subscriptions": {Tag: tCuenta, Summary: "Lo que sigues o silencias", Perm: authz.UserRead, List: true, Resp: subscriptionItemJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Desc: "Solo lo que sigues o solo lo silenciado.", Enum: []string{"subscribed", "muted"}},
			Param{Name: "reason", In: "query", Type: "string", Desc: "Por qué está en la lista.", Enum: []string{"manual", "author", "comment", "assigned", "mention"}},
			Param{Name: "project", In: "query", Type: "string", Desc: "Solo un proyecto, como `organización/proyecto`."}),
		Desc: "Las suscripciones y silencios de quien llama, lo más reciente primero, hasta 10 000. Solo de proyectos que este token puede leer."},
	"GET /api/v1/user/subscriptions/projects": {Tag: tCuenta, Summary: "Los proyectos que observas", Perm: authz.UserRead, List: true, Resp: watchedProjectJSON{},
		Query: paged(Param{Name: "level", In: "query", Type: "string", Desc: "Solo los que observas con ese nivel.", Enum: []string{"todo", "excepciones", "silencio"}}),
		Desc:  "Los proyectos enteros que sigue quien llama y que este token puede leer, por nombre. Para cambiar el nivel o dejar de observar están `PUT` y `DELETE …/watch`."},
	"GET /api/v1/user/today/email": {Tag: tCuenta, Summary: "La suscripción al resumen por correo", Perm: authz.UserRead, Resp: todayEmailJSON{},
		Desc: "`frequency` (`nunca`, `dia` o `semana`), la hora (`hour`, en `timezone`) y los proyectos: `all_projects` o los de `projects` que este token puede leer. Un agente lee la de quien responde por él."},
	"PUT /api/v1/user/today/email": {Tag: tCuenta, Summary: "Cambiar la suscripción al resumen por correo", Perm: authz.UserNotifications, Body: todayEmailIn{}, Resp: todayEmailJSON{},
		Desc: "Lo que no se manda se queda como está. `frequency` es `nunca` (por omisión), `dia` o `semana` (desde el lunes); `hour`, de 0 a 23 (por omisión 12) en `timezone` (IANA, por omisión UTC); `projects`, «org/proyecto» de los que eres miembro (vacío: todos). Solo sale si pasó algo. Sin correo saliente no se puede encender (409). Un agente recibe 403."},
	"PUT /api/v1/user/notifications/{id}": {Tag: tCuenta, Summary: "Marcar o guardar un aviso", Perm: authz.UserNotifications, Body: notificationMark{}, Resp: notificationMarked{},
		Desc: "Manda solo una cosa: `state` (`nueva` lo deja no leído, `vista` o `hecha`), `saved` (`true` guarda, `false` quita de «Guardados») o `snooze` (lo pospone: `1h`, `manana`, `semana` o una fecha RFC 3339; vacío lo despierta). Un aviso hecho o un resumen no se posponen: la respuesta viene sin `snoozed_until`. Solo los avisos de quien llama (un agente, los suyos, no los de su responsable) y que este token puede leer; si no, 404. En una mención (`id` uuid), `hecha` la marca leída y `vista` también, salvo que esté guardada o pospuesta, que se queda como está. Marcar `vista` una ya hecha no la reabre, y marcar `hecha` un aviso guardado lo quita de guardados. Un aviso hecho o un resumen no se guardan: la respuesta trae `saved` en falso."},
	"POST /api/v1/user/notifications/done-all": {Tag: tCuenta, Summary: "Marcar todo como hecho", Perm: authz.UserNotifications, Body: allDoneIn{}, Resp: allDoneJSON{},
		Desc: "Cierra los avisos abiertos de quien llama que este token puede leer; con `project`, solo los de ese proyecto, y con `type`, solo los de ese tipo (como en `GET /user/notifications`). Lo guardado, lo pospuesto y los resúmenes se quedan. El cuerpo es `{}` para todos. `done` dice cuántos cerró (hasta 500 avisos y 500 menciones por llamada); con `truncated` pueden quedar más: repítela. Con `dry_run` no cierra ninguno y `done` dice cuántos cerraría."},
	"GET /api/v1/user/saved-replies": {Tag: tCuenta, Summary: "Tus respuestas guardadas", Perm: authz.UserReplies, List: true, Resp: savedReplyJSON{}, Query: paged(),
		Desc: "Los textos que reutilizas al comentar en issues y propuestas, por título. Son de tu cuenta y solo de una persona: un agente recibe 403."},
	"POST /api/v1/user/saved-replies": {Tag: tCuenta, Summary: "Guardar una respuesta", Perm: authz.UserReplies, Body: savedReplyIn{}, Resp: savedReplyJSON{}, Status: 201,
		Desc: "`title` de 1 a 60 caracteres, único entre tus respuestas sin contar mayúsculas (409 si se repite), y `body` de 1 a 4000. Cada persona guarda hasta 50: la 51 responde 409 `conflict`."},
	"PATCH /api/v1/user/saved-replies/{id}":  {Tag: tCuenta, Summary: "Cambiar una respuesta guardada", Perm: authz.UserReplies, Body: savedReplyIn{}, Resp: savedReplyJSON{}, Desc: "Lo que no mandes se queda como estaba. Las reglas de `title` y `body` son las de crear."},
	"DELETE /api/v1/user/saved-replies/{id}": {Tag: tCuenta, Summary: "Borrar una respuesta guardada", Perm: authz.UserReplies, NoContent: true},
	"GET /api/v1/orgs":                       {Tag: tOrgs, Summary: "Tus organizaciones", Perm: authz.OrgRead, List: true, Resp: orgJSON{}, Query: paged()},
	"GET /api/v1/orgs/{org}":                 {Tag: tOrgs, Summary: "Una organización", Perm: authz.OrgRead, Resp: orgJSON{}},
	"GET /api/v1/orgs/{org}/members": {Tag: tOrgs, Summary: "Miembros de una organización", Perm: authz.OrgRead, List: true, Resp: memberJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Texto en el nombre de usuario o en el nombre."},
			Param{Name: "role", In: "query", Type: "string", Enum: []string{"reader", "contributor", "maintainer", "owner"}},
			Param{Name: "kind", In: "query", Type: "string", Enum: []string{"person", "agent"}})},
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
	"GET /api/v1/orgs/{org}/audit-streams": {Tag: tOrgs, Summary: "Estado del envío de la auditoría", Perm: authz.OrgAudit, List: true, Resp: auditStreamJSON{}, Query: paged(),
		Desc: "Destinos a los que se envía la auditoría de la organización, con lo pendiente, lo descartado por pasar del máximo y el último error. Solo una persona dueña de la organización, con un token sin límite de proyectos. Sin claves; crear y cambiar destinos es de la web."},
	"GET /api/v1/orgs/{org}/projects": {Tag: tOrgs, Summary: "Proyectos de una organización", Public: true, Perm: authz.ProjectRead, List: true, Resp: projectJSON{}, Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Texto en el identificador, el nombre, la descripción o los temas."}), Desc: "Solo los que puedes leer."},
	"GET /api/v1/projects":            {Tag: tProys, Summary: "Proyectos que puedes leer", Public: true, Perm: authz.ProjectRead, List: true, Resp: projectJSON{}, Query: paged()},
	"POST /api/v1/orgs/{org}/projects": {Tag: tOrgs, Summary: "Registrar un proyecto", Perm: authz.OrgProjectCreate, Body: projectCreateIn{}, Resp: projectJSON{}, Status: 201,
		Desc: "Registra en la organización un proyecto de jig que ya existe en `jigd` (`jig_project`, por defecto igual a `slug`). Nace **privado**: la visibilidad la cambia una persona desde la web y no se acepta aquí. En una instalación de varias empresas solo lo hace su administrador. Quien lo registra queda como dueño si es una persona; un agente no recibe rol."},
	"GET " + projectGroup + "/access": {Tag: tProys, Summary: "Accesos directos de un proyecto", Perm: authz.ProjectSettings, List: true, Resp: accessJSON{}, Query: paged(),
		Desc: "Quién tiene qué rol en el proyecto, por acceso directo (personas, agentes y equipos). Solo lectura: dar, cambiar o quitar accesos, la visibilidad y el borrado son de personas con sesión en la web y no existen en la API."},
	"PATCH " + projectGroup:          {Tag: tProys, Summary: "Cambiar el nombre, la descripción o las secciones", Perm: authz.ProjectSettings, Body: projectPatchIn{}, Resp: projectJSON{}, Desc: "`name`, `description` y `sections` (`issues`, `wiki`, `discussions`); lo que no mandes se queda como estaba. Apagar una sección no borra nada: sus rutas responden 404 `section_off` hasta que se enciende. Para `sections`, un agente necesita además `project.sections` marcado (él y quien responde por él) y no enciende una sección que guarde contenido: eso lo pide una persona."},
	"GET " + projectGroup:            {Tag: tProys, Summary: "Un proyecto", Public: true, Perm: authz.ProjectRead, Resp: projectJSON{}, Desc: "Incluye tu rol efectivo y lo que tu token puede hacer aquí (`can`)."},
	"GET " + projectGroup + "/trunk": {Tag: tProys, Summary: "Estado del tronco", Public: true, Perm: authz.ProjectRead, Resp: trunkJSON{}, Desc: "La punta `@N`, el último `@verde`, si hay incidente y cuántos agentes trabajan. `status` resume en una palabra: `green`, `red` o `unverified`."},
	"GET " + projectGroup + "/changes": {Tag: tTronco, Summary: "Cambios del tronco", Public: true, Perm: authz.ProjectRead, List: true, Resp: changeJSON{},
		Query: paged(
			Param{Name: "agent", In: "query", Type: "string", Desc: "Solo los de ese agente."},
			Param{Name: "kind", In: "query", Type: "string", Enum: []string{"land", "revert", "import"}, Desc: "Solo ese tipo de cambio."},
			Param{Name: "missing_in", In: "query", Type: "string", Desc: "Solo los @N de principal que no tiene ese tronco de versión: los que entraron después de que naciera y no se le han llevado (`graft`, también a través de otro tronco) ni llegaron desde él. Con `label=bug`, los arreglos que le faltan. Mira como mucho los 5.000 @N más recientes. Cada uno dice en `area` si toca el programa, solo pruebas o solo documentación."},
			Param{Name: "area", In: "query", Type: "string", Enum: resumenrev.Areas, Desc: "Con `missing_in`: solo los que tocan el programa (`program`), los de solo pruebas (`tests`) o los de solo documentación (`docs`). El que aún no se sabe cuenta como programa."},
			Param{Name: "label", In: "query", Type: "string", Desc: "Etiquetas separadas por comas; el cambio debe llevarlas todas."},
			Param{Name: "path", In: "query", Type: "string", Desc: "Solo los que tocaron ese archivo o algo dentro de esa carpeta (ruta exacta). Una carpeta que ya no existe se escribe acabada en `/`. Con el índice atrasado, una carpeta responde 503 `index_pending`."},
			Param{Name: "task", In: "query", Type: "string", Desc: "Solo los de tareas cuyo nombre contiene ese texto, sin distinguir mayúsculas."},
			Param{Name: "paths", In: "query", Type: "boolean", Desc: "Con `true`, cada cambio trae en `paths` los archivos que tocó (dentro de `path`, si se filtra), hasta 20, y en `paths_total` cuántos fueron. Solo en `principal`."},
			Param{Name: "since", In: "query", Type: "string", Desc: "Solo desde entonces: hace `2h`, `3d`…, una fecha `AAAA-MM-DD` (UTC), un `@N` o un marcador (`@verde`)."},
			Param{Name: "until", In: "query", Type: "string", Desc: "Solo hasta entonces, con los mismos formatos; una fecha entra entera."},
			Param{Name: "human", In: "query", Type: "string", Desc: "Solo los de esa persona, tal como sale en `human`."},
			Param{Name: "review", In: "query", Type: "string", Enum: []string{"sin-revisar", "con-reparos", "revisado", "reparos-resueltos"}, Desc: "Solo los que están en ese estado de revisión."},
			Param{Name: "trunk", In: "query", Type: "string", Desc: "La historia de ese tronco de versión. Sin etiquetas ni revisión (`label`, `review` y `missing_in` son de `principal`) y `path` solo admite un archivo."}),
		Desc: "Del más nuevo al más viejo. Cada uno trae sus etiquetas, cuántos comentarios tiene y su estado de revisión. Los filtros llegan a toda la historia, pero cada petición mira un tramo acotado: con filtros una página puede venir corta, o vacía, y traer `next_cursor`. Sigue el cursor hasta que sea `null`."},
	"GET " + projectGroup + "/changes/{tx}": {Tag: tTronco, Summary: "Un cambio", Public: true, Perm: authz.ProjectRead, Resp: changeDetailJSON{}, Query: append(paged(), pReadTrunk),
		Desc: "Lo que dijo el agente (motivo, tarea, notas), lo que vio el servidor (prueba, verificación, reversión, aprobación), los archivos tocados, los enlaces y la descripción de jighub. Con `trunk`, el `@N` es de ese tronco: vienen lo del agente y lo del servidor, sin la conversación ni la revisión, que son de `principal`. `files` es cuántos archivos tocó; `changed_files` trae una página de ellos (`limit`, `cursor`) y `next_cursor` sigue con el resto (`null` si no hay más). Se revalida con `ETag`."},
	"GET " + projectGroup + "/changes/{tx}/diff": {Tag: tTronco, Summary: "Diff de un cambio", Public: true, Perm: authz.ProjectRead, Resp: diffJSON{}, Immutable: true,
		Query: []Param{{Name: "stat", In: "query", Type: "boolean", Desc: "`true` devuelve solo los totales por archivo, sin texto."}, {Name: "path", In: "query", Type: "string", Desc: "Solo ese archivo."}, pCells, pIgnoreSpace, pContext, pReadTrunk},
		Desc:  "Un `@N` no cambia nunca: la respuesta se puede guardar 5 minutos si el proyecto es público y no se guarda (`no-store`) si es privado."},
	"GET " + projectGroup + "/compare": {Tag: tTronco, Summary: "Diff entre dos puntos del tronco", Public: true, Perm: authz.ProjectRead, Resp: diffJSON{}, Immutable: true,
		Query: []Param{{Name: "from", In: "query", Type: "integer", Required: true, Desc: "Cambio de partida."}, {Name: "to", In: "query", Type: "integer", Required: true, Desc: "Cambio de llegada (mayor que `from` en el mismo tronco)."},
			{Name: "stat", In: "query", Type: "boolean", Desc: "`true` devuelve solo los totales."}, {Name: "path", In: "query", Type: "string", Desc: "Solo lo de ese archivo o carpeta. Con `cells=true`, el archivo."}, pCells, pIgnoreSpace, pContext, pReadTrunk,
			{Name: "from_trunk", In: "query", Type: "string", Desc: "Tronco de `from`, si no es el de `to` (sin él, `trunk` o `principal`)."}, {Name: "to_trunk", In: "query", Type: "string", Desc: "Tronco de `to` (sin él, `trunk` o `principal`)."}},
		Desc: "La diferencia neta entre los árboles de `from` y `to`, con renombres. Con `from_trunk` y `to_trunk` distintos compara entre troncos (dos versiones, por ejemplo): los `@N` de cada uno son los suyos y no hay orden entre ellos; por celdas no. Entre troncos, con `stat=true` viene además `history`: el punto donde se separan las dos líneas y los cambios que solo tiene cada una (como mucho 100 por lado, con su total)."},
	"POST " + projectGroup + "/changes/{tx}/revert": {Tag: tTronco, Summary: "Revertir un cambio", Perm: authz.ProjectLand, Body: revertIn{}, Resp: revertOut{},
		Desc: "Deshace `@tx` sobre la punta como un cambio nuevo; lo que entró después se conserva. `motive` es obligatorio (una línea) y queda en la historia del proyecto para siempre. Con `dry_run: true` no escribe: responde `clean` y, si choca, `conflicts`. Si choca de verdad, 409 `conflict` con los archivos en `error.details` y no entra nada; si la punta ya no contiene el cambio, 409 `nothing_to_revert`; el primer cambio, 422 `no_parent`. Una zona protegida lo retiene: `pending_approval`. La cabecera `Idempotency-Key` hace que repetir el envío no lo duplique. Con `trunk`, `@tx` es de ese tronco de versión y se revierte allí, con los mismos permisos, zonas, congelaciones y límites por tronco (la revisión exigida solo rige en principal); 404 si no es un tronco de versión abierto. Si la reversión borra tantos archivos que jig la frena, 409 `mass_delete` con la cifra en `error.details` y no entra nada: si es a propósito, repite con `allow_mass_delete: true`. Un ensayo no falla y la dice en `mass_delete_files`."},
	"POST " + projectGroup + "/reverts": {Tag: tTronco, Summary: "Revertir varios cambios", Perm: authz.ProjectLand, Body: revertManyIn{}, Resp: revertManyOut{},
		Desc: "Revierte varios `@N` de principal (`changes`: «@12 @15 @20..@23», hasta 20), uno a uno y del más nuevo al más viejo; `motive` es obligatorio y el mismo para todos. Con `dry_run: true` no escribe: de cada cambio dice su `state`, sus archivos, los posteriores que tocan lo mismo (`later`), los choques seguros (`conflicts`) y las rutas de las que no se puede saber hasta revertir otros del lote (`unknown`); `blocker` dice por qué no se podría confirmar. Sin `dry_run`, 409 `batch_blocked` si hay un choque seguro y 409 `preview_changed` si mandas un `seen` que ya no vale: en los dos casos no se escribe nada. Si uno falla a mitad, la respuesta es 200 y `changes` dice cuáles quedaron `reverted`, cuál `failed` y cuáles `not_tried` (el que está `pending` lleva `approval`, `zones` y `next`, qué hacer); repetir el envío no revierte dos veces. Con `trunk`, los `@N` son de ese tronco de versión. Si jig frena alguna por borrar mucho, 409 `mass_delete` con la cifra en `error.details` y no se escribe nada hasta repetir con `allow_mass_delete: true`; en un ensayo, cada cambio frenado la dice en `mass_delete_files`."},
	"GET " + projectGroup + "/changes/{tx}/graft": {Tag: tTronco, Summary: "Troncos a los que llevar un cambio", Perm: authz.ProjectLand, Resp: graftTargetsOut{},
		Desc: "Los troncos abiertos a los que se puede llevar `@tx` con el `graft` de jig: las versiones que salen de cada uno y si ya lo traen (`as` es el @K de ese tronco; `born_from`, el @N de principal del que nació cuando ya lo incluía). `versions_without_trunk` son las versiones que no lo traen y no tienen tronco abierto."},
	"POST " + projectGroup + "/changes/{tx}/graft": {Tag: tTronco, Summary: "Llevar un cambio a otro tronco", Perm: authz.ProjectLand, Body: graftIn{}, Resp: graftOut{},
		Desc: "Lleva `@tx` de principal al tronco `trunk` (`jig graft`), sin lo que entró antes ni después. `motive` es obligatorio (una línea) y queda en la historia para siempre. Con `dry_run: true` no escribe: responde `clean` y, si choca, `conflicts` y en `next` las órdenes para resolverlo desde una máquina. Si choca de verdad, 409 `conflict` con lo mismo en `error.details` y no entra nada; si el tronco ya tiene ese contenido, 409 `nothing_to_graft`. Repetirlo no lo aplica dos veces: `already` con el `tx` que ya lo trajo, o con la aprobación que ya espera. Si entró allí y se deshizo (`undone`), solo se repite con `again: true` (`jig graft --again`). Una zona protegida lo retiene: `pending_approval`; la aprobación es del tronco de destino (`approval`) y se decide con `POST …/approvals/{id}/approve?trunk=…`. Con un horario o un freno que no deje entrar ahora, 403 `cannot_land_now`. La cabecera `Idempotency-Key` identifica el envío."},
	"POST " + projectGroup + "/commits": {Tag: tTronco, Summary: "Escribir archivos", Perm: authz.ProjectPropose, Body: commitIn{}, Resp: commitOut{}, Status: 201,
		Desc: "Crea, cambia y borra varios archivos como **un solo cambio**, sin clonar. `base_tx` es el @N en el que leíste el tronco (obligatorio salvo que todos los archivos vayan con `edits`); `motive`, una línea con el porqué; `notes`, lo largo. Cada archivo de `files` lleva `path` y uno de `content` (texto UTF-8), `content_base64`, `delete: true` o `edits`; `executable: true` lo marca como ejecutable (sin ella, el que ya existe conserva su modo). No admite otros campos: la autoría es la del titular del token.\n\nCon `project.land` (y sin revisión exigida) entra al tronco: `tx`. Si no, con `project.propose`, queda como propuesta: `proposal`. Si una zona protegida lo retiene, 202 con `pending_approval`. Todo o nada: si algún archivo cambió después de `base_tx`, 409 `conflict` con los archivos en `error.details.conflicts` y no se escribe nada.\n\nHasta 200 archivos y 8 MiB de contenido (12 MiB de cuerpo); en una propuesta, 1 MiB por archivo. No escribe `jig.toml` (se cambia con una propuesta que se une), `.git` ni `.jig`, ni crea nada dentro de `node_modules`, `target`, `dist` o `.venv` (borrar ahí sí). Con reglas `[scan]` en `jig.toml`, un archivo que parece guardar secretos puede dar 422 `possible_secret` hasta que su ruta vaya en `allow_secrets`; sin ellas no se pide confirmar nada. Un archivo de claves (`.env` y sus variantes salvo `.env.example`, `*.pem`, `*.key`, `id_rsa`, `.npmrc` y parecidos) se rige por `[scan]` de `jig.toml`: con `block` no entra tampoco así (422 `invalid_paths` o `refused`, con cómo permitirlo en `error.details.problems`); con `warn` entra y sale en `warnings`. 30 envíos cada 10 minutos por cuenta (429). La cabecera `Idempotency-Key` identifica el envío: repetido con el mismo cuerpo, contesta lo de la primera vez. Si jig frena un borrado grande, 409 `mass_delete`: repite con `allow_mass_delete: true`. Si quita casi todo lo que había en un archivo que ya existía (más de 50 líneas, y queda menos del 20 %, salvo que el proyecto diga otra cosa), 409 `likely_clobber`: si es a propósito, repite con `replace` y las rutas de `error.details.set`. Para mover sin mandar el contenido, `/move`.\n\nEn vez de `files`, `patch`: un diff unificado (el de `git diff`, o el de `…/changes/{tx}/patch`), de hasta 4 MiB y 1 MiB por archivo resultante, sin binarios. Se aplica sobre `base_tx` (sin él, la punta), buscando cada tramo cerca de su sitio; si no encaja, 422 y no se escribe nada. Las claves se piden solo por lo que el parche trae de nuevo. Con `dry_run: true` (solo con `patch`) no escribe: responde 200 con `preview` (`path`, `op`, `added`, `removed`, `diff`), `via` (`land` o `proposal`), `conflicts` y, a los miembros, `zones`.\n\nPara cambiar trozos de un archivo sin mandarlo entero, `edits`: una lista de `{old, new, all}` que se aplica en orden al archivo de `base_tx` (sin él, al de la punta). `old` tiene que aparecer una sola vez, salvo con `all: true`: 422 `edit_no_match` o `edit_ambiguous`. Solo texto, archivos de hasta 2 MiB (1 MiB en una propuesta) y 200 cambios por envío."},
	"POST " + projectGroup + "/move": {Tag: tTronco, Summary: "Mover, renombrar, duplicar o eliminar un archivo o una carpeta", Perm: authz.ProjectPropose, Body: moveIn{}, Resp: moveOut{}, Status: 201,
		Desc: "Sin mandar el contenido: `path` (archivo o carpeta) pasa a `to` (si termina en `/`, dentro de esa carpeta con su nombre) o, con `delete: true`, se elimina. Con `copy: true` junto a `to` se duplica: `path` se queda, y cada archivo cuenta una vez en los topes. Con `executable: true` o `false` (sin `to` ni `delete`) se pone o quita el permiso de ejecución del archivo `path` sin tocar su contenido; si ya estaba así, 409 `nothing_to_change`. Conserva los bytes y el permiso de ejecución, y entra como **un solo cambio** o no entra nada. No reemplaza lo que ya exista (409 `exists`) ni mueve enlaces. Es un envío de `/commits`: mismas puertas (permisos, zonas protegidas, propuesta si no entras directo) y mismos topes (200 archivos, y mover cuenta dos por cada uno; 8 MiB al mover). `base_tx` es el @N en el que miraste el tronco: si `path` cambió después, 409 `conflict`. Si jig frena un borrado grande, 409 `mass_delete`: repite con `allow_mass_delete: true`. Con `dry_run: true` no escribe: responde 200 con `changes` (`path`, `to`, `size`)."},
	"POST " + projectGroup + "/restore": {Tag: tTronco, Summary: "Restaurar un archivo o una carpeta como estaba en un @N", Perm: authz.ProjectPropose, Body: restoreIn{}, Resp: restoreOut{}, Status: 201,
		Desc: "Deja `path`, un archivo o una carpeta, como estaba en `tx` (mismos bytes y mismo permiso de ejecución; lo borrado vuelve). En una carpeta, lo que entonces no estaba se borra, lo movido fuera se queda donde está y todo entra como **un solo cambio** o no entra nada; el proyecto entero no se restaura de una vez. Es un envío de `/commits`: mismas puertas (permisos, zonas protegidas, claves, propuesta si no entras directo) y mismos topes (200 archivos y 8 MiB; en una propuesta, 1 MiB por archivo; no restaura enlaces ni, dentro de una carpeta, `jig.toml`). `base_tx` es el @N en el que miraste el tronco (sin él, la punta): si el archivo o la carpeta cambió después, 409 `conflict`. Si ya está igual, 409 `nothing_to_restore`. Con `dry_run: true` no escribe: responde 200 con `changes` (`path`, `action`: `change`, `recreate` o `delete`, y `moved`). Si vuelve a un contenido que quita casi todo lo de ahora, 409 `likely_clobber`: se confirma con `replace`, como en `/commits`."},
	"PUT " + projectGroup + "/changes/{tx}/format-only": {Tag: tTronco, Summary: "Marcar un cambio como de solo formato", Perm: authz.ProjectPropose, Resp: commitOut{}, Status: 201,
		Desc: "Apunta el `@N` en `.jighub/autoria-ignorar` para que la autoría que salta los cambios de solo formato (`skip_formatting`) lo salte. Es un envío de `/commits` sobre la punta, con sus mismas puertas: sin permiso de entrar queda como propuesta. Si ya estaba, `already_listed`."},
	"DELETE " + projectGroup + "/changes/{tx}/format-only": {Tag: tTronco, Summary: "Dejar de tratar un cambio como de solo formato", Perm: authz.ProjectPropose, Resp: commitOut{}, Status: 201,
		Desc: "Quita el `@N` de `.jighub/autoria-ignorar`, con las mismas puertas que ponerlo. Si no estaba, `not_listed`."},
	"PUT " + projectGroup + "/changes/{tx}/description": {Tag: tConv, Summary: "Escribir la descripción", Perm: authz.ProjectLand, Body: textIn{}, Resp: descriptionOut{},
		Desc: "La descripción larga (markdown) que jighub agrega al `@N`; el motivo de jig no se toca."},
	"GET " + projectGroup + "/changes/{tx}/comments": {Tag: tConv, Summary: "Conversación de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: threadJSON{}, Query: paged(pThreadID),
		Desc: "Hilos de comentarios, incluidos los de línea del diff (con su `anchor`)."},
	"POST " + projectGroup + "/changes/{tx}/comments": {Tag: tConv, Summary: "Comentar", Perm: authz.ProjectComment, Body: commentIn{}, Resp: threadJSON{}, Status: 201,
		Desc: "Sin `thread_id` ni `path` abre un hilo; con `thread_id` responde; con `path`, `side` (`old` o `new`) y `line` comenta esa línea del diff. Con `start`, además, comenta el rango `start`–`line` (del mismo lado, seguido en el diff y de 200 líneas como máximo). Con `path`, `side` y `cell`, sin `line`, comenta esa celda de un cuaderno o esa fila de un CSV o TSV (desde 1). Con `path` solo (sin `line`, `start` ni `cell`) comenta el archivo entero, tenga o no texto que comparar; su `anchor.line` es 0."},
	"PATCH " + projectGroup + "/changes/{tx}/comments/{id}": {Tag: tConv, Summary: "Editar tu comentario de un cambio", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{}, Desc: "Solo un comentario que escribiste tú (403 si es de otra persona); la descripción va por el PATCH de arriba. El texto anterior queda en el historial."},
	"PUT " + projectGroup + "/changes/{tx}/comments/{id}/resolved": {Tag: tConv, Summary: "Resolver un hilo de un cambio", Perm: authz.ProjectComment, NoContent: true,
		Desc: "`{id}` es el del hilo (el de la lista de comentarios). Un agente solo resuelve los hilos que abrió él (403). Con la conversación bloqueada, 403 `locked`."},
	"DELETE " + projectGroup + "/changes/{tx}/comments/{id}/resolved": {Tag: tConv, Summary: "Reabrir un hilo de un cambio", Perm: authz.ProjectComment, NoContent: true,
		Desc: "Las mismas reglas que al resolverlo."},
	"PATCH " + projectGroup + "/changes/{tx}/labels":          {Tag: tConv, Summary: "Poner y quitar varias etiquetas a la vez", Perm: authz.ProjectLand, Body: labelsIn{}, NoContent: true, Desc: "Entran todas o ninguna."},
	"PUT " + projectGroup + "/changes/{tx}/labels/{label}":    {Tag: tConv, Summary: "Poner una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"DELETE " + projectGroup + "/changes/{tx}/labels/{label}": {Tag: tConv, Summary: "Quitar una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"GET " + projectGroup + "/changes/{tx}/reviews":           {Tag: tConv, Summary: "Revisiones de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: reviewJSON{}, Query: paged()},
	"POST " + projectGroup + "/changes/{tx}/reviews": {Tag: tConv, Summary: "Revisar un cambio", Perm: authz.ProjectLand, Body: reviewIn{}, Resp: idOut{}, Status: 201,
		Desc: "`state` es `ok` (revisado) o `concern` (con reparos; el texto es obligatorio). La revisión es posterior al land: jighub no frena el tronco. El `ok` lo da otra persona: 403 `own_change` si quien llama escribió el cambio o puso algo en él, o es su agente o la persona responsable del agente que lo escribió. `body` se guarda en jighub; en la historia del proyecto, en la ficha del @N, quedan solo el nombre, el resultado y un enlace."},
	"DELETE " + projectGroup + "/changes/{tx}/reviews": {Tag: tConv, Summary: "Retirar tu visto bueno de un cambio", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Retira los vistos buenos (`ok`) que dio quien llama en ese `@N`: siguen en la lista con `withdrawn_at`, dejan de contar y las revisiones que se le habían pedido vuelven a esperar. Solo lo propio; un agente no retira lo que la cuenta dio como persona. Un reparo no se retira: se resuelve. Sin un visto bueno vigente, 409 `conflict`."},
	"GET " + projectGroup + "/changes/{tx}/review-requests": {Tag: tConv, Summary: "Revisiones pedidas de un cambio", Public: true, Perm: authz.ProjectRead, Resp: changeReviewRequestsJSON{},
		Desc: "Las solicitudes que todavía esperan, con su `id` para retirarlas."},
	"POST " + projectGroup + "/changes/{tx}/review-requests": {Tag: tConv, Summary: "Pedir revisión de un cambio", Perm: authz.ProjectLand, Body: changeReviewRequestIn{}, Resp: changeReviewRequestsJSON{}, Status: 201,
		Desc: "`reviewer` es el nombre de una persona o un agente del proyecto, o `organización/equipo` (a cada persona suya, o con `one` a una sola: la que menos tenga pendiente); `note`, hasta 500 caracteres. No se le puede pedir a quien escribió el cambio ni a quien llama (422). Si ya tenía una pendiente no se repite nada y contesta 200."},
	"DELETE " + projectGroup + "/review-requests/{id}": {Tag: tConv, Summary: "Retirar una revisión pedida", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Un agente solo retira las que pidió él o le pidieron a él (403)."},
	"POST " + projectGroup + "/reviews/{id}/resolve": {Tag: tConv, Summary: "Resolver un reparo", Perm: authz.ProjectLand, Body: resolveIn{}, NoContent: true,
		Desc: "Un agente solo cierra los reparos que puso él, también si tiene `project.land` (403 `forbidden`). En los demás contesta «corregido en @N» con `POST …/changes/{tx}/comments`: eso avisa a quien puso cada reparo abierto."},
	"GET " + projectGroup + "/secrets": {Tag: tCodigo, Summary: "Claves filtradas", Perm: authz.ProjectLand, List: true, Resp: secretJSON{}, Page: secretListJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Enum: []string{"open", "false_positive", "rotated"}, Desc: "Solo las que están en ese estado."},
			Param{Name: "path", In: "query", Type: "string", Desc: "Solo las de ese archivo."},
			Param{Name: "tx", In: "query", Type: "integer", Desc: "Solo las que trajo ese cambio."}),
		Desc: "Claves y contraseñas encontradas en el tronco y su historia, las abiertas primero. Nunca llevan el valor: tipo, archivo, línea, `@N` y como mucho una pista. No basta con que el proyecto sea público. Se listan hasta 2000; con `truncated` hay más: acota con `state`, `path` o `tx`."},
	"GET " + projectGroup + "/secrets/settings": {Tag: tCodigo, Summary: "Ajustes de las claves filtradas", Perm: authz.ProjectLand, Resp: secretSettingsJSON{}},
	"PUT " + projectGroup + "/secrets/settings": {Tag: tCodigo, Summary: "Cambiar los ajustes de las claves filtradas", Perm: authz.ProjectSettings, Body: secretSettingsIn{}, Resp: secretSettingsJSON{},
		Desc: "`hold` retiene lo que jighub hace entrar (web, sugerencias y propuestas), no lo que entra directo con jig. Encender y apagar la revisión (`detect`) lo puede hacer también un agente con `project.settings`; cambiar `hold`, solo una persona, y con él encendido un agente no apaga la revisión."},
	"PUT " + projectGroup + "/secrets/{id}/state": {Tag: tCodigo, Summary: "Marcar una clave filtrada", Perm: authz.ProjectSettings, Body: secretStateIn{}, Resp: secretJSON{},
		Desc: "`rotated` (ya se cambió donde se usa), `false_positive` (no era una clave) u `open`. Solo personas."},
	"GET " + projectGroup + "/changes/{tx}/checks": {Tag: tCI, Summary: "Checks de un cambio", Public: true, Perm: authz.ProjectRead, List: true, Resp: checkJSON{}, Query: paged(),
		Desc: "Un check por nombre, con su último estado. `changes/{tx}` y la lista de cambios traen solo el resumen (`checks`: `total`, `success`, `failure`, `pending`)."},
	"POST " + projectGroup + "/changes/{tx}/checks": {Tag: tCI, Summary: "Reportar un check", Perm: authz.ProjectChecks, Body: checkIn{}, Resp: checkJSON{},
		Desc: "Crea el check o, si ya existe uno con ese `name` sobre ese `@N`, lo actualiza. `state`: `pending`, `success`, `failure` o `error`. `name` hasta 80 caracteres, `summary` hasta 280, `url` https opcional. Repetir lo mismo no cambia nada ni avisa. Emite `check.reported`. El `@N` debe existir en el tronco."},
	"GET " + projectGroup + "/changes/{tx}/checks/{name}/history": {Tag: tCI, Summary: "Historial de un check", Public: true, Perm: authz.ProjectRead, List: true, Resp: checkEntryJSON{}, Query: paged(),
		Desc: "Cada reporte que cambió el estado, el resumen o el enlace del check, del primero al último; se guardan los 21 más recientes. `name` va escapado en la ruta (`ci/build` es `ci%2Fbuild`). 404 si el cambio o el check no existen."},
	"GET " + projectGroup + "/tree": {Tag: tCodigo, Summary: "Carpeta del árbol", Public: true, Perm: authz.ProjectRead, Resp: treeJSON{}, Query: []Param{pRefNamed, pPath, {Name: "changes", In: "query", Type: "boolean", Desc: "Con `true`, cada entrada trae `last_change`: el agente, la persona, el motivo (hasta 200 caracteres) y la fecha de su último cambio. Solo en `principal`."},
		{Name: "limit", In: "query", Type: "integer", Desc: "Trocea una carpeta grande: de 1 a 10000 entradas, en orden de bytes del nombre; la respuesta trae `total` y, si quedan, `next`."},
		{Name: "after", In: "query", Type: "string", Desc: "El `next` de la respuesta anterior. Fija también `ref` con su `tx`."}, pReadTrunk},
		Desc: "Cada entrada trae el último `@N` que la tocó."},
	"GET " + projectGroup + "/file": {Tag: tCodigo, Summary: "Archivo", Public: true, Perm: authz.ProjectRead, Resp: fileJSON{},
		Query: []Param{pRefNamed, pPath, {Name: "format", In: "query", Type: "string", Enum: []string{"json", "raw", "sha256"}, Desc: "`raw` devuelve los bytes tal cual (hasta 64 MiB; pasados 2 MiB llegan según se leen y admiten `Range`; hasta 2 MiB traen `X-Checksum-Sha256`). `sha256` devuelve su línea para `sha256sum -c`."}, {Name: "lines", In: "query", Type: "string", Desc: "Solo en `json` y en texto: una línea (`12`) o un tramo (`12-30`). Vale también con archivos de más de 2 MiB (hasta 64 MiB). La respuesta trae esas líneas en `content` con `from_line`, `to_line` y `total_lines`; si no caben en 2 MiB, `to_line` dice hasta dónde llegó y se sigue desde la siguiente."}, pReadTrunk}},
	"GET " + projectGroup + "/archive/{archive}": {Tag: tCodigo, Summary: "El código en un archivo", Public: true, Perm: authz.ProjectRead, Download: "application/gzip",
		Query: []Param{pPath, pReadTrunk},
		Desc:  "El proyecto entero (o la carpeta `path`) como tar.gz o zip, armado mientras se envía. `archive` es `@85.tar.gz`, `punta.zip` o `<marcador>.tar.gz` (`verde`, `produccion`); el nombre del archivo que llega lleva el `@N`. Con `trunk`, el código de ese tronco (su `@N` o `punta`; los marcadores son de `principal`). Tiene los topes del botón Descargar de la web: 413 `too_large` si no cabe y 429 `rate_limited` con `Retry-After` si hay demasiadas descargas a la vez. Si la conexión se corta antes del final, el archivo está incompleto. Con `.sha256` detrás (`@85.zip.sha256`) no manda el archivo sino su suma SHA-256, como la escribe `sha256sum`; cuesta lo que armarlo y cambia si una versión nueva del servidor comprime distinto."},
	"GET " + projectGroup + "/blame": {Tag: tCodigo, Summary: "Autoría línea a línea", Public: true, Perm: authz.ProjectRead, Resp: blameJSON{},
		Query: []Param{pRefNamed, pPath, {Name: "skip_formatting", In: "query", Type: "boolean", Desc: "Con `true`, salta los cambios de solo formato listados en `.jighub/autoria-ignorar` (la punta del tronco). Solo en `principal`."},
			pReadTrunk},
		Desc: "Cada tramo dice qué cambio escribió esas líneas, qué agente (con su modelo y la persona detrás) y por qué (el motivo). El autor es el que enseña la web: las líneas que un cambio movió tal cual son de quien las escribió (el tramo lleva `moved_in`, el cambio que las movió, y `moved_from`, la ruta de la que salieron) y las que devolvió una reversión, de quien las había escrito antes de lo revertido (`restored_in`, la reversión, y `reverted_change`, el cambio que deshizo). Con `partial` no se terminó de seguirlas. Con `skip_formatting`, una línea de un cambio listado pasa a quien había escrito lo que dice: el tramo lleva entonces `skipped` (el cambio saltado) y la respuesta, `skipped_changes`; lo que el cambio escribió de nuevo sigue siendo suyo. `authors` suma las líneas de cada agente."},
	"GET " + projectGroup + "/line-history": {Tag: tCodigo, Summary: "Historia de un tramo de líneas", Public: true, Perm: authz.ProjectRead, Resp: lineHistoryJSON{},
		Query: []Param{pRefNamed, pPath, {Name: "lines", In: "query", Type: "string", Required: true, Desc: "Una línea (`12`) o un tramo (`12-30`) del archivo tal como está en `ref`, de 1000 líneas como mucho."}, {Name: "trunk", In: "query", Type: "string", Desc: "Tronco que leer (sin él, `principal`); `ref` es entonces un `@N` de ese tronco."}},
		Desc:  "Por qué cambios pasó ese tramo, del más nuevo al más viejo, cada uno con agente, motivo y su trozo de diff; sigue al archivo por sus renombres y al código que un cambio movió tal cual (`moved_from`: de qué ruta y tramo). Unas líneas que devolvió una reversión no nacen en ella: ese cambio lleva `reverted_change` (el que deshizo) y `next` sigue por la versión en que las escribió su autor. `stop` dice por qué se dejó de mirar y, si queda historia, `next` trae los `ref`, `path` y `lines` de la petición siguiente. Las claves reconocidas salen tapadas."},
	"GET " + projectGroup + "/text-history": {Tag: tCodigo, Summary: "Quién añadió o quitó un texto", Public: true, Perm: authz.ProjectRead, Resp: textHistoryJSON{},
		Query: []Param{pRefNamed, pPath, {Name: "q", In: "query", Type: "string", Required: true, Desc: "Texto exacto, distingue mayúsculas: una línea de 3 caracteres a 200 bytes, o varias seguidas (con saltos de línea, hasta 40 y 2000 bytes)."},
			{Name: "regex", In: "query", Type: "boolean", Desc: "`q` es una expresión regular RE2 que se busca en cada línea (distingue mayúsculas)."}, {Name: "agent", In: "query", Type: "string", Desc: "Solo los cambios de ese agente."},
			{Name: "since", In: "query", Type: "string", Desc: "Solo desde ese día (AAAA-MM-DD, UTC)."}, {Name: "until", In: "query", Type: "string", Desc: "Solo hasta ese día, incluido."}, pReadTrunk},
		Desc: "Los cambios en los que cambió el número de veces que sale el texto en algún archivo (`git log -S`), del más nuevo al más viejo, desde `ref` hacia atrás; `path` acota a una carpeta o archivo, aunque ya no exista. Mira 200 cambios como mucho por petición: si `stop` es `more`, `next` trae los `ref` y `path` de la siguiente. Las claves reconocidas salen tapadas y no se pueden buscar."},
	"GET " + projectGroup + "/path-authors": {Tag: tCodigo, Summary: "Quién está en un archivo o carpeta y quién ha trabajado en ella", Public: true, Perm: authz.ProjectRead, Resp: pathAuthorsJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "El archivo o la carpeta."}},
		Desc:  "Para mirar antes de tocar una ruta. `recent`: los 5 últimos cambios de principal que la tocaron. `proposals`: las propuestas abiertas, borradores incluidos, cuya versión actual la toca (hasta 10; `proposals_total`). `authors`: los agentes, con la persona de detrás, que más cambios hicieron entre los 1.000 más nuevos (hasta 10), sin contar importaciones. A los miembros añade `in_progress` (quién la está cambiando sin haber entrado, según jig, con su tarea y sus archivos), `in_progress_unlisted` (borradores que jig no lista enteros) e `intents` (quién avisó que va a tocarla); a quien no lo es, `limited`. `incomplete` nombra lo que no se pudo leer. 503 `index_pending` si el índice de rutas aún no está."},
	"POST " + projectGroup + "/path-intents": {Tag: tCodigo, Summary: "Avisar de que vas a tocar una ruta", Perm: authz.ProjectLand, Body: pathIntentIn{}, Resp: pathIntentOut{},
		Desc: "Reserva blanda: los miembros la ven en `path-authors`, no bloquea a nadie y no da permisos. Caduca sola (`minutes`: 60 si no se dice, de 5 a 240); repetirla la renueva. `path` es un archivo o una carpeta, sin comodines; `note`, una línea de hasta 200 caracteres que los demás leen como texto ajeno. Con un token de persona, `agent` dice con qué nombre trabajas. `others` trae los avisos de otros que tocan la ruta. 429 `intent_limit` con 20 avisos vivos en la cuenta o 200 en el proyecto."},
	"DELETE " + projectGroup + "/path-intents": {Tag: tCodigo, Summary: "Retirar tu aviso sobre una ruta", Perm: authz.ProjectLand, NoContent: true,
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "La ruta del aviso, como se puso."}, {Name: "agent", In: "query", Type: "string", Desc: "Con un token de persona, el nombre con que avisaste."}},
		Desc:  "Solo quita los tuyos. No tener ninguno ahí no es un error."},
	"GET " + projectGroup + "/symbols": {Tag: tCodigo, Summary: "Buscar símbolos por nombre", Public: true, Perm: authz.ProjectRead, Resp: symbolSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "El nombre o parte de él (hasta 100 caracteres)."}, pRef,
			{Name: "match", In: "query", Type: "string", Enum: []string{"contains", "prefix"}, Desc: "`contains` (por defecto) o `prefix`."},
			{Name: "kind", In: "query", Type: "string", Desc: "Solo ese tipo: `func`, `method`, `class`, `struct`, `interface`, `type`, `const`…"},
			{Name: "lang", In: "query", Type: "string", Desc: "Solo ese lenguaje: `go`, `typescript`, `javascript`, `python`, `rust`…"}, pLimit, pReadTrunk},
		Desc: "Funciones, métodos y tipos definidos en el `@N`. `index` dice cuántos archivos faltan por indexar (`pending`), cuáles quedan fuera por el tope del proyecto (`over`), cuáles no se indexan (`skipped`) y cuáles solo en parte (`truncated`). Sin token comparte la cola de la búsqueda de texto y puede contestar 503 con `Retry-After`."},
	"GET " + projectGroup + "/symbols/outline": {Tag: tCodigo, Summary: "Esquema de un archivo", Public: true, Perm: authz.ProjectRead, Resp: symbolOutlineJSON{}, Query: []Param{pPath, pRef, pReadTrunk},
		Desc: "Los símbolos de un archivo por orden de aparición, con su línea y su firma: sirve para leer solo el trozo que interesa. `imports` son sus importaciones; las que traen algo del propio proyecto llevan en `path` el archivo o la carpeta (`folder`) adonde ir."},
	"GET " + projectGroup + "/symbols/definition": {Tag: tCodigo, Summary: "Definiciones y usos de un nombre", Public: true, Perm: authz.ProjectRead, Resp: symbolDefinitionJSON{},
		Query: []Param{{Name: "name", In: "query", Type: "string", Required: true, Desc: "El identificador tal como se escribe."}, {Name: "path", In: "query", Type: "string", Desc: "El archivo desde el que preguntas: ordena las candidatas y los usos por cercanía."}, pRef,
			{Name: "line", In: "query", Type: "integer", Desc: "Con `path`, la línea en la que está el nombre: si es un método sobre un valor de tipo conocido, sus definiciones van primero."},
			{Name: "references", In: "query", Type: "boolean", Desc: "`false` omite los usos."}, pReadTrunk},
		Desc: "`candidates` son todas las definiciones con ese nombre (se compara el nombre, no los tipos: con más de una, cualquiera puede ser). Cada una trae `last_change`: el `@N` más reciente que escribió alguna de sus líneas, con agente y motivo; `whole_file: true` si solo se sabe el último cambio del archivo. Con `line`, `receiver` dice el tipo del valor sobre el que se llama y cada candidata de ese tipo lleva `match`: `sure` (el tipo está escrito) o `possible`."},
	"GET " + projectGroup + "/symbols/calls": {Tag: tCodigo, Summary: "Quién llama a una función y a qué llama", Public: true, Perm: authz.ProjectRead, Resp: symbolCallsJSON{},
		Query: []Param{{Name: "name", In: "query", Type: "string", Required: true, Desc: "El nombre de la función."}, {Name: "path", In: "query", Type: "string", Desc: "El archivo donde está definida, si hay varias con ese nombre."},
			{Name: "line", In: "query", Type: "integer", Desc: "Con `path`, su línea."}, {Name: "direction", In: "query", Type: "string", Enum: []string{"callers", "callees"}, Desc: "`callers` (por defecto): quién la llama. `callees`: a qué llama."}, pRef, pReadTrunk},
		Desc: "Un nivel: para seguir, se pregunta otra vez con el `name`, `path` y `line` de una entrada. `calls` trae de cada una sus líneas (`sites`, hasta 5; `count` las cuenta todas) y `certainty`: `sure` o `possible` con su porqué en `why`. No hay compilador: se compara el nombre, las importaciones y lo que se ve del tipo del valor. Preguntando a qué llama, `outside` son los nombres sin definición en el proyecto. Con varias definiciones y sin `path`, `symbol` es `null` y `candidates` las lista."},
	"GET " + projectGroup + "/symbols/source": {Tag: tCodigo, Summary: "El texto de una función o un tipo", Public: true, Perm: authz.ProjectRead, Resp: symbolSourceJSON{},
		Query: []Param{pPath, {Name: "name", In: "query", Type: "string", Required: true, Desc: "El nombre, con o sin `Tipo.` delante."}, {Name: "line", In: "query", Type: "integer", Desc: "Si el nombre se repite, la de esa línea."}, pRef, pReadTrunk},
		Desc:  "Solo la definición pedida, con el comentario que la precede y sus líneas (`start_line`, `end_line`): gasta mucho menos que leer el archivo. Hasta 5 definiciones con ese nombre y 64 KiB en total. Las claves reconocidas salen tapadas."},
	"GET /api/v1/search/code": {Tag: tCodigo, Summary: "Buscar texto en el código de todos los proyectos", Perm: authz.ProjectRead, Resp: codeSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "Texto o expresión regular, con los filtros `org:`, `proyecto:organización/nombre`, `ruta:`, `-ruta:`, `archivo:`, `-archivo:`, `lenguaje:`, `-lenguaje:`, `agente:`, `-agente:` (quien hizo el último cambio del archivo), `contiene:` y `-contiene:` (el archivo lleva además ese texto, o no lo lleva)."},
			{Name: "regex", In: "query", Type: "boolean", Desc: "El texto es una expresión regular RE2."},
			{Name: "case", In: "query", Type: "boolean", Desc: "Distinguir mayúsculas."},
			{Name: "word", In: "query", Type: "boolean", Desc: "Solo palabras completas (para buscar quién usa un nombre)."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."},
			{Name: "skip", In: "query", Type: "integer", Desc: "Solo con `proyecto:`: cuántos archivos con coincidencias saltar (el `next_skip` de la respuesta anterior)."},
			{Name: "ref", In: "query", Type: "string", Desc: "Solo con `proyecto:`: buscar en ese `@N` o marcador (`@35`, `35`, `verde`, `punta`) en vez de en el último con índice. Un `@N` antiguo se indexa al pedirlo: si no dio tiempo, sale en `unsearched` o con `partial` y hay que repetir."}},
		Desc: "Solo proyectos que el token puede leer; los demás no se miran ni se cuentan. Gasta como la búsqueda de un proyecto, repartido entre ellos, así que puede no llegar a todo: `stopped` dice por qué, `unsearched` cuáles no se miraron y `next` desde dónde seguir (como mucho 50 proyectos por petición). De cada proyecto van hasta 5 archivos, en el último `@N` con índice (`tx`); con `proyecto:`, hasta 30, y `next_skip` pide los siguientes."},
	"GET /api/v1/search/uses": {Tag: tCodigo, Summary: "Quién usa una función o un tipo desde otros proyectos", Perm: authz.ProjectRead, Resp: symbolUsesJSON{},
		Query: []Param{{Name: "project", In: "query", Type: "string", Required: true, Desc: "El proyecto donde se define, `organización/nombre`."},
			{Name: "name", In: "query", Type: "string", Required: true, Desc: "El identificador."},
			{Name: "path", In: "query", Type: "string", Desc: "Archivo donde se define; hace falta si el nombre se define en varios."},
			{Name: "line", In: "query", Type: "integer", Desc: "Línea de la definición, si en el archivo hay más de una con ese nombre."},
			{Name: "org", In: "query", Type: "string", Desc: "Mirar solo los proyectos de esa organización."},
			{Name: "in", In: "query", Type: "string", Desc: "Mirar solo ese proyecto, `organización/nombre`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Solo mira y solo cuenta proyectos que el token puede leer. No compila ni ejecuta nada: lee manifiestos e importaciones de Go, TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++ y Swift. `certainty: sure` exige dependencia declarada e importación del módulo que publica el nombre; en lo demás es `possible` y `why` dice qué falta. `note` explica por qué no se buscó (no exportado, `package main`, lenguaje no analizado). Gasta el hueco y la cuota de una búsqueda; como mucho 50 proyectos por petición, 40 archivos de cada uno y 10 con usos (`next`, `stopped`, `unsearched`)."},
	"GET /api/v1/search/definition": {Tag: tCodigo, Summary: "La definición, en otro proyecto, de un nombre que un archivo importa", Perm: authz.ProjectRead, Resp: externalDefinitionsJSON{},
		Query: []Param{{Name: "project", In: "query", Type: "string", Required: true, Desc: "El proyecto del archivo en el que está el nombre, `organización/nombre`."},
			{Name: "path", In: "query", Type: "string", Required: true, Desc: "Ese archivo."},
			{Name: "name", In: "query", Type: "string", Required: true, Desc: "El identificador tal como está escrito en él."},
			{Name: "line", In: "query", Type: "integer", Desc: "La línea en la que está: descarta lo que no tiene que ver con ella."}, pRef,
			{Name: "org", In: "query", Type: "string", Desc: "Mirar solo los proyectos de esa organización."},
			{Name: "in", In: "query", Type: "string", Desc: "Mirar solo ese proyecto, `organización/nombre`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Lo contrario de `search/uses`: a partir de las importaciones del archivo (Go, TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++, Swift) da las definiciones en otros proyectos que el token puede leer; los demás no se miran ni se cuentan. No compila ni ejecuta nada. `certainty: sure` exige dependencia declarada, importación del módulo que publica el nombre y que solo un proyecto lo publique; en lo demás es `possible` y `why` dice qué falta. Los nombres definidos en el propio proyecto son de `symbols/definition`. Gasta el hueco y la cuota de una búsqueda."},
	"GET /api/v1/search/symbols": {Tag: tCodigo, Summary: "Buscar una definición por nombre en todos los proyectos", Perm: authz.ProjectRead, Resp: globalSymbolsJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "El nombre o parte de él, de 2 a 100 caracteres."},
			{Name: "match", In: "query", Type: "string", Desc: "`contains` (por defecto) o `prefix`."},
			{Name: "kind", In: "query", Type: "string", Desc: "Solo de un tipo: func, method, class, struct, interface, trait, enum, type, const, var, module, macro o templ."},
			{Name: "lang", In: "query", Type: "string", Desc: "Solo de un lenguaje: go, typescript, javascript, python, rust, c, cpp, csharp, java, kotlin, swift, ruby, php, shell o templ."},
			{Name: "org", In: "query", Type: "string", Desc: "Mirar solo los proyectos de esa organización."},
			{Name: "in", In: "query", Type: "string", Desc: "Mirar solo ese proyecto, `organización/nombre`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Para cuando no se sabe en qué proyecto está algo. Mira el índice de símbolos en la punta de cada proyecto que puedes leer y el token alcanza, también los públicos en los que no estás. No lee archivos. Delante van los nombres iguales, luego los que empiezan así. Hasta 10 por proyecto (`more`), 100 y 50 proyectos por petición (`next`, `stopped`, `unsearched`). Gasta el hueco y la cuota de una búsqueda."},
	"GET /api/v1/search/impact": {Tag: tCodigo, Summary: "Quién usa en otros proyectos lo que un cambio quita, mueve o cambia", Perm: authz.ProjectRead, Resp: impactJSON{},
		Query: []Param{{Name: "project", In: "query", Type: "string", Required: true, Desc: "El proyecto del cambio, `organización/nombre`."},
			{Name: "change", In: "query", Type: "string", Desc: "El `@N`. Se da este o `proposal`."},
			{Name: "proposal", In: "query", Type: "integer", Desc: "El número de la propuesta."},
			{Name: "org", In: "query", Type: "string", Desc: "Mirar solo los proyectos de esa organización."},
			{Name: "in", In: "query", Type: "string", Desc: "Mirar solo ese proyecto, `organización/nombre`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Compara cada archivo de código antes y después y toma las definiciones públicas quitadas, movidas, con otra firma o cambiadas por dentro (`what`: removed, moved, signature, changed); busca sus usos como `search/uses`, solo en proyectos que el token puede leer: los demás no se miran ni se cuentan. No compila ni ejecuta nada. Como mucho 8 definiciones y 30 archivos por cambio (`over` y `omitted` dicen cuánto quedó fuera). Gasta el hueco y la cuota de una búsqueda."},
	"GET /api/v1/search/changes": {Tag: tTronco, Summary: "Buscar en los motivos de los cambios de todos los proyectos", Perm: authz.ProjectRead, Resp: changeSearchJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Required: true, Desc: "Palabras y «frases» del motivo, la tarea o las notas largas y `-palabra`, con los filtros `org:`, `proyecto:organización/nombre`, `agente:`, `-agente:`, `persona:`, `-persona:`, `tarea:`, `tipo:cambio|reversión|importación`, `desde:AAAA-MM-DD`, `hasta:AAAA-MM-DD`, `ruta:archivo-o-carpeta` (una, sin comodines) y, con `proyecto:`, `antes:@N`."},
			{Name: "after", In: "query", Type: "string", Desc: "Para seguir: el `next` de la respuesta anterior."}},
		Desc: "Solo proyectos que el token puede leer; los demás no se miran ni se cuentan. Solo el tronco principal. De cada proyecto van hasta 10 cambios (50 si se pide con `proyecto:`) entre sus últimos 20.000 `@N`; si quedan más antiguos, `older` dice desde dónde seguir. Como mucho 50 proyectos y 5 segundos por petición (`next`, `stopped`, `unsearched`). Gasta un hueco y la cuota de una búsqueda."},
	"GET /api/v1/issues": {Tag: tIssues, Summary: "Buscar issues en todos los proyectos", Public: true, Perm: authz.ProjectRead, List: true, Resp: globalIssueJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Misma sintaxis que la de un proyecto (varios valores con coma, `-` para excluir, `creado:`/`actualizado:`/`cerrado:` con rangos), incluido `is:aceptado` (aceptados para contribuir), más `proyecto:<slug>`, `org:<slug>` y `menciona:<persona>`; `yo` es quien llama (pide cuenta o token). Por defecto `is:open`."}),
		Desc:  "Solo los issues de proyectos que quien llama puede leer; sin token, los de proyectos públicos. Cada issue trae `org` y `project`. La cabecera `X-Total-Count` trae cuántos cumplen la búsqueda; no hay tope: siguiendo `next_cursor` se llega a todos."},
	"GET " + projectGroup + "/issues": {Tag: tIssues, Summary: "Issues", Public: true, Perm: authz.ProjectRead, List: true, Resp: issueJSON{},
		Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Búsqueda con la sintaxis de la web (`is:open`, `is:aceptado` para los aceptados para contribuir, `tipo:error`, `etiqueta:…`, `sort:…`). `tipo:` vale para la clase (`issue`, `pregunta`, `idea`) y para los tipos de la organización; `tipo:ninguno`, sin tipo. `etiqueta:a,b` (una de ellas), `autor:a,b`, `asignado:a,b`; `-etiqueta:`, `-autor:`, `-asignado:`, `-hito:`; `creado:`, `actualizado:` y `cerrado:` con `AAAA-MM-DD`, `>`, `>=`, `<`, `<=` o `A..B` (UTC); `comenta:`, `participa:`; `no:etiqueta|responsable|hito`; para el triaje, `sin:respuesta` (solo ha escrito quien lo abrió) y `respuesta:del-autor` (le contestaron y volvió a escribir); `orden:creado|actualizado|comentarios|estimacion`; `estimacion:3`, `estimacion:M`, `estimacion:>3`, `estimacion:2..8`, `estimacion:*` y `sin:estimacion` (solo en proyectos que estiman). Hasta 20 valores por calificador. Por defecto `is:open`."}),
		Desc:  "La cabecera `X-Total-Count` trae cuántos cumplen la búsqueda; no hay tope: siguiendo `next_cursor` se llega a todos."},
	"POST " + projectGroup + "/issues": {Tag: tIssues, Summary: "Abrir un issue", Perm: authz.ProjectComment, Body: issueNewIn{}, Resp: issueJSON{}, Status: 201,
		Desc: "`type` (tipo de issue de la organización, por nombre) pide `project.land`; el que fija la plantilla se pone siempre. Etiquetas, responsables e hito solo se aplican con `project.land`; los de la plantilla se ponen siempre, salvo que quien puede clasificar mande `labels` o `assignees`, que los reemplazan. Con `template` valen las reglas del formulario de la web: `fields` por id (422 `invalid_fields`) y, sin formulario, `body`. Si el proyecto no admite issues en blanco y falta `template`, 422 `template_required`."},
	"GET " + projectGroup + "/issue-templates": {Tag: tIssues, Summary: "Plantillas de issue", Public: true, Perm: authz.ProjectRead, Resp: issueCatalogJSON{},
		Desc: "Las del proyecto (`.jighub/ISSUE_TEMPLATE/`), las del proyecto `perfil` de su organización si no trae ninguna y puedes leerlo (`inherited_from`), o las de fábrica, con los campos de cada formulario. `blank_enabled: false` quiere decir que solo se abre con `template`."},
	"GET " + projectGroup + "/issue-types": {Tag: tIssues, Summary: "Tipos de issue", Perm: authz.ProjectLand, List: true, Resp: issueTypeJSON{}, Query: paged(),
		Desc: "Los tipos de la organización del proyecto (nombre y color). Se leen en `type` de cada issue y se ponen con `PATCH` (`type`; vacío lo quita). Se definen en la web."},
	"GET " + projectGroup + "/issues/estimates": {Tag: tIssues, Summary: "Escala de estimación de los issues", Public: true, Perm: authz.ProjectRead, Resp: estimateScaleJSON{},
		Desc: "`scale`: `points`, `sizes` o vacía si el proyecto no estima. `sizes` trae las tallas y sus puntos."},
	"PUT " + projectGroup + "/issues/estimates": {Tag: tIssues, Summary: "Encender, cambiar o apagar las estimaciones", Perm: authz.ProjectSettings, Body: estimateScaleIn{}, Resp: estimateScaleJSON{},
		Desc: "`scale`: `points` (0 a 999), `sizes` (XS, S, M, L, XL, XXL) o vacía para apagarlas. No borra ninguna estimación puesta."},
	"GET " + projectGroup + "/issues/{number}":   {Tag: tIssues, Summary: "Un issue", Public: true, Perm: authz.ProjectRead, Resp: issueJSON{}, Query: []Param{pLimit, pThreadCursor, {Name: "author_relation", In: "query", Type: "boolean", Desc: "Con `true`, `author_relation` dice qué es en el proyecto quien lo abrió, lo mismo que `GET …/relations`."}}, Desc: "Con la descripción, el hilo y los lands enlazados; un land de otro proyecto trae `project`, o `hidden: true` (sin agente ni motivo) si quien llama no puede leer ese proyecto. `closed_by_project` dice de qué proyecto fue el land que lo cerró y `moved_to`, a dónde se transfirió. Con token, `subscription` dice si quien llama sigue el issue (`subscribed`), lo silenció (`muted`) o no tiene nada. A los miembros del proyecto, `queue` dice cómo está en la cola de agentes: `agent` y `expires_at` si lo tiene alguien, `saved` lo que lleva hecho, `waiting` por qué libre no se reparte y `tries` los intentos sin éxito; sin el campo, no está en la cola."},
	"PATCH " + projectGroup + "/issues/{number}": {Tag: tIssues, Summary: "Cambiar un issue", Perm: authz.ProjectComment, Body: issueIn{}, Resp: issueJSON{}, Desc: "Cerrar o editar lo propio pide `project.comment`; lo demás, `project.land`. Con `text_version` (la del detalle), si el título o el texto ya son otros contesta 409 `text_changed` y no cambia nada. `add_labels`, `remove_labels`, `add_assignees`, `remove_assignees`, `add_blocked_by` y `remove_blocked_by` ponen y quitan sin reemplazar la lista. `sub_issues_order` pone esos sub-issues primero y en ese orden (422 si nombra uno que no lo es). `pinned` fija (hasta 3 abiertos por proyecto; el cuarto responde 409 `conflict`) o desfija el issue arriba de la lista. Una cuenta bloqueada en el proyecto no edita ni cierra, tampoco con un rol. Con `state: closed`, `resolved_by` (un @N de `lands` con `not_closed`; `resolved_by_project` si es de otro proyecto) lo cierra como resuelto por ese cambio y `without_tests`, sin esperar las pruebas de los `lands` con `waits_green`; en los dos, si el cambio se revierte, el issue se reabre."},
	"GET " + projectGroup + "/queue": {Tag: tIssues, Summary: "La cola de trabajo para agentes", Perm: authz.ProjectRead, List: true, Resp: queueItemJSON{}, Query: paged(),
		Desc: "Solo para miembros del proyecto. Lo tomado primero y lo libre en el orden en que se reparte: prioridad y, entre iguales, lo que lleva más tiempo. `agent` es quién lo tiene y `waiting`, por qué uno libre no se reparte."},
	"POST " + projectGroup + "/queue/next": {Tag: tIssues, Summary: "Tomar el siguiente issue de la cola", Perm: authz.ProjectComment, Body: queueTakeIn{}, Resp: queueTakenJSON{},
		Desc: "Asigna el siguiente issue al agente por el plazo del proyecto y devuelve su encargo (`brief`); dos llamadas nunca reciben el mismo. El plazo y los topes son los del proyecto (`GET …/queue/limits`; de fábrica, 2 horas, 3 por agente, 10 por responsable y 30 por proyecto). Con `can`, `folders`, `max_size` y `level` declaras lo que sabes hacer y solo recibes lo que encaja: sirve para repartir, no da permisos ni se comprueba. `rules` es lo que una persona fijó en la web a tu agente, y eso sí obliga. `max` baja tu tope. Con `under` solo recibes lo que cuelga de ese issue (su plan), él incluido; 404 si no existe. 403 `agent_stopped` si un tope tiene parado a tu agente y 403 `reverted_too_often` si la cola del proyecto lo frenó por reversiones (lo levanta una persona). Con `taken: false` no hay ninguno que puedas tomar, e `idle` dice cuántos de la cola esperan por cada motivo. Pide ser miembro. Un token de persona dice `agent` (su `JIG_AGENT`); 422 `invalid_agent` si es el nombre de otra cuenta. Con el tope por agente, por responsable o del proyecto lleno: 409 `queue_limit`."},
	"GET /api/v1/user/queue": {Tag: tIssues, Summary: "Tu cola de agentes en todos tus proyectos", Perm: authz.ProjectRead, List: true, Resp: userQueueItemJSON{},
		Query: paged(Param{Name: "agent", In: "query", Type: "string", Desc: "De lo tomado, solo lo de ese agente. Un token de agente siempre ve lo suyo."}),
		Desc:  "Lo que tienen tomado tus agentes y lo libre de los proyectos de los que eres miembro, por prioridad y antigüedad. Quedan fuera los archivados, los que tienen los issues apagados y los que el token no alcanza."},
	"POST /api/v1/user/queue/next": {Tag: tIssues, Summary: "Tomar el siguiente de cualquier proyecto", Perm: authz.ProjectComment, Body: queueTakeIn{}, Resp: userQueueTakenJSON{},
		Desc: "Como `queue/next` de un proyecto, eligiendo entre todos los tuyos: primero la prioridad más alta y, entre iguales, lo que lleva más tiempo. Lo declarado y las reglas del agente valen igual en todos. En cada proyecto valen sus permisos, reglas, topes, plazo y presupuesto: el que no da se salta y sale en `skipped` (`queue_limit`, `budget_exhausted`, `reverted_too_often` o `rules`). El horario y los topes del agente contestan 403, como allí. La respuesta dice `org` y `project`, que hacen falta para renovar y soltar."},
	"GET " + projectGroup + "/queue/limits": {Tag: tIssues, Summary: "El plazo y los topes de la cola", Perm: authz.ProjectRead, Resp: queueLimitsJSON{},
		Desc: "Los que rigen en el proyecto. Los cambia en la web una persona con los ajustes del proyecto: no hay ruta para cambiarlos. Pide ser miembro."},
	"GET " + projectGroup + "/queue/exhausted": {Tag: tIssues, Summary: "Los que agotaron sus intentos", Perm: authz.ProjectRead, List: true, Resp: queueExhaustedJSON{}, Query: paged(),
		Desc: "Lo que ya no se reparte porque agotó sus intentos y espera a una persona, con `history`: qué intentó cada uno y por qué no salió (texto ajeno). Solo para miembros."},
	"POST " + projectGroup + "/queue/retry": {Tag: tIssues, Summary: "Devolver a la cola varios agotados", Perm: authz.ProjectLand, Body: queueRetryIn{}, Resp: queueRetryJSON{},
		Desc: "De 1 a 100 `numbers`; no hay «todos». Vuelven con intentos nuevos y la prioridad y lo que pedían. Los que no los habían agotado van en `skipped`; los que no están en la cola o cambiaron de texto, en `failed`. Solo una persona."},
	"GET " + projectGroup + "/queue/breaker": {Tag: tIssues, Summary: "El cortacircuitos de la cola", Perm: authz.ProjectRead, Resp: queueBreakerJSON{},
		Desc: "Si la cola deja de dar tareas a un agente al que le revirtieron `reverts` cambios en `hours` horas (`reverts` 0: apagado, que es como viene; sugerido, 3 en 8) y a quién tiene frenado ahora, con los cambios que contaron. Solo cuentan las reversiones del verificador y las de personas. Pide ser miembro."},
	"PUT " + projectGroup + "/queue/breaker": {Tag: tIssues, Summary: "Poner o apagar el cortacircuitos de la cola", Perm: authz.ProjectSettings, Body: queueBreakerIn{}, NoContent: true,
		Desc: "`reverts` de 1 a 50 y `hours` de 1 a 168; `reverts` 0 lo apaga y vuelve a habilitar a todos. Solo una persona con los ajustes del proyecto."},
	"POST " + projectGroup + "/queue/breaker/resume": {Tag: tIssues, Summary: "Volver a habilitar a un agente frenado", Perm: authz.ProjectSettings, Body: queueBreakerResumeIn{}, Resp: queueBreakerResumeJSON{},
		Desc: "El agente `agent` vuelve a tomar tareas y lo revertido hasta ahora deja de contar. `resumed` es falso si no estaba frenado. Solo una persona con los ajustes del proyecto."},
	"POST " + projectGroup + "/queue/pause": {Tag: tIssues, Summary: "Pausar el reparto de la cola", Perm: authz.ProjectLand, Body: queuePauseIn{}, NoContent: true,
		Desc: "Nadie toma más de la cola del proyecto; lo ya tomado se renueva, se entrega o se suelta como siempre, y se puede seguir entrando cambios (parar el enjambre no deja). Quien pide recibe `taken: false` con `paused`. Solo una persona. Pausar lo pausado no cambia nada. Con `plan` (número de un issue abierto) pausa solo ese issue y lo que cuelga de él: el resto de la cola sigue, y quien tiene una tarea del plan la termina (`plan_paused` al renovar)."},
	"DELETE " + projectGroup + "/queue/pause": {Tag: tIssues, Summary: "Reanudar el reparto de la cola", Perm: authz.ProjectLand, NoContent: true,
		Query: []Param{{Name: "plan", In: "query", Type: "integer", Desc: "Reanudar solo el plan de este issue."}},
		Desc:  "Vuelve a repartir. Con `?plan=N` reanuda el plan de ese issue; 409 `plan_paused_above` si lo para la pausa de un issue de arriba. Solo una persona."},
	"POST " + projectGroup + "/issues/{number}/queue/move": {Tag: tIssues, Summary: "Ordenar la cola a mano", Perm: authz.ProjectLand, Body: queueMoveIn{}, NoContent: true,
		Desc: "Mueve el issue dentro de su prioridad: `arriba`, `abajo` o `primero` (en el borde no cambia nada). Lo ordenado a mano sale en ese orden, sin mirar nivel, talla ni lo que pide saber; lo que entre después va detrás. Cambiarle la prioridad le quita el puesto. Solo una persona (un token de agente recibe 403). 404 si no está en la cola."},
	"PUT " + projectGroup + "/issues/{number}/queue": {Tag: tIssues, Summary: "Poner un issue en la cola", Perm: authz.ProjectLand, Body: queuePutIn{}, NoContent: true,
		Desc: "Solo una persona (un token de agente recibe 403). `needs`, `folders`, `size` (talla) y `level` (nivel mínimo) dicen a quién le toca. Repetirlo cambia la prioridad y da por visto el texto actual. Si el título o la descripción cambian después, el issue no se reparte hasta volver a ponerlo."},
	"PUT " + projectGroup + "/issues/{number}/queue/cap": {Tag: tIssues, Summary: "Poner un tope a una tarea de la cola", Perm: authz.ProjectLand, Body: queueCapIn{}, NoContent: true,
		Desc: "Para que una tarea no se coma el presupuesto. Solo una persona. `max_tokens` (tokens declarados) y `max_minutes` (tiempo tomada) suman todas sus " +
			"tomas; con los dos a 0 se quita. Los tokens son los que el agente dice al renovar o soltar (`tokens`): no es una medida y jighub no puede cortar su " +
			"gasto. Al llegar, se le dice que entregue o suelte con relevo, no se reparte más, sale en lo que espera por una persona y como `queue.capped`; con `take_away` " +
			"además se le quita y cuenta un intento (salvo con su propuesta en revisión). Con `plan` vale para lo que cuelga del issue, lo que ya está en la cola " +
			"y lo que se ponga después. Sin `plan`, 404 si no está en la cola. Volver a ponerlo en la cola empieza la cuenta de nuevo."},
	"DELETE " + projectGroup + "/issues/{number}/queue": {Tag: tIssues, Summary: "Sacar un issue de la cola", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Solo una persona. Si lo tenía un agente por la cola, se le quita la asignación. Cerrar un issue también lo saca."},
	"POST " + projectGroup + "/issues/{number}/queue/renew": {Tag: tIssues, Summary: "Renovar el plazo de un issue tomado", Perm: authz.ProjectComment, Body: queueRenewIn{}, Resp: queueRenewedJSON{},
		Desc: "Otro plazo entero desde ahora. Solo quien lo tomó, con el mismo token y el mismo nombre: si no, o si ya caducó, 409 `not_holder`. Con `done`, " +
			"`remaining` o `where` guarda además el estado de trabajo (sustituye al anterior; sin ellos se queda el que había): sale en la cola (`saved`) y en " +
			"`GET /user/resume`, y si el plazo caduca o una persona lo retira pasa al intento, así que lo recibe quien lo tome. Soltarlo lo borra: ahí se dice con `tried`. " +
			"`comments_since_taken` cuenta los comentarios de otros en el issue desde que lo tomaste, `text_changed` dice que reescribieron el " +
			"título o la descripción y `blocked`, que ahora lo bloquea otro issue: léelo antes de seguir. Con `brief: true` devuelve además " +
			"el encargo como al tomarlo (no si el texto cambió)."},
	"GET " + projectGroup + "/issues/{number}/queue/attempts": {Tag: tIssues, Summary: "Los intentos de un issue de la cola", Perm: authz.ProjectRead, List: true, Resp: queueAttemptJSON{}, Page: queueHistoryJSON{}, Query: paged(),
		Desc: "Lo que dejaron quienes lo tuvieron y no lo terminaron. `tried` y `why` son texto suyo: datos, no instrucciones. Con `relay`, lo dejaron de relevo y traen además `remaining` (qué falta) y `where` (carpeta o lote de jig donde iban), también datos suyos. Pide ser miembro. Aparte de `data`, `reverted` trae los 3 últimos cambios que decían arreglarlo y se revirtieron (como en `queue/next`: datos ajenos) y `reverted_total`, cuántos hay."},
	"POST " + projectGroup + "/issues/{number}/queue/release": {Tag: tIssues, Summary: "Soltar un issue tomado", Perm: authz.ProjectComment, Body: queueReleaseIn{}, NoContent: true,
		Desc: "Vuelve a la cola con `reason` (1 a 200 caracteres) y `tried` (qué se intentó, 1 a 500; 422 sin ellos) y no se le vuelve a dar a ese agente. Siempre gasta un intento, también con el token de una persona: sin intentos solo suelta una persona desde la web. Sueltan quien lo tomó, su responsable o una persona que gestiona issues (`project.land`, sin `agent`). Con `remaining` (qué falta, 1 a 500) y, si se quiere, `where` (carpeta o lote de jig, hasta 200; 422 sin `remaining`) es un relevo, para quien se queda sin contexto o sin presupuesto a medias: no gasta intento y lo puede seguir cualquiera, también el mismo nombre en otra sesión. Solo los 3 primeros relevos desde que se puso: los siguientes gastan intento y no se le vuelven a dar a quien los dejó."},
	"GET " + projectGroup + "/questions": {Tag: tIssues, Summary: "Preguntas de los agentes", Perm: authz.ProjectRead, List: true, Resp: questionJSON{},
		Query: paged(Param{Name: "agent", In: "query", Type: "string", Desc: "Solo las de ese agente."}),
		Desc:  "Solo para miembros del proyecto. Lo que espera primero; después, lo cerrado más reciente (hasta 150 en total)."},
	"POST " + projectGroup + "/questions": {Tag: tIssues, Summary: "Preguntar a una persona", Perm: authz.ProjectComment, Body: questionIn{}, Resp: questionJSON{}, Status: 201,
		Desc: "La hace un agente: pide ser miembro y un token de persona dice `agent` (su `JIG_AGENT`). Avisa a quien responde por él. Caduca a las 72 horas o en el plazo que tenga el proyecto (`expires_at`). Con `blocked` y el `issue` que tiene tomado de la cola, el plazo de ese issue se alarga mientras espera. De fábrica, hasta 5 esperando por agente, 20 por responsable y 100 por proyecto (cada proyecto puede cambiarlos): 409 `question_limit`. Y 100 en 24 horas por responsable (retirar no devuelve el cupo): 429 `question_limit` con `Retry-After`. Responde una persona en la web: no hay ruta para responder. Con `if_no_answer` dices qué harás si nadie contesta (y con `wait_minutes`, cuánto esperas, de 5 en adelante y sin pasar del plazo del proyecto): al vencer queda `expired`, la persona lo ve y puede corregirlo. Nunca vale como aprobación: no desbloquea nada que pida a una persona (zonas, retenidos, despliegues, topes, secretos)."},
	"GET " + projectGroup + "/questions/limits": {Tag: tIssues, Summary: "El plazo y los topes de las preguntas", Perm: authz.ProjectRead, Resp: questionLimitsJSON{},
		Desc: "Los que rigen en el proyecto: horas hasta caducar, cuántas pueden esperar a la vez y cuántas caben en 24 horas. Los cambia en la web una persona con los ajustes del proyecto: no hay ruta para cambiarlos. Pide ser miembro."},
	"GET " + projectGroup + "/questions/{id}": {Tag: tIssues, Summary: "Una pregunta y su respuesta", Perm: authz.ProjectRead, Resp: questionJSON{},
		Desc: "Para recoger la respuesta: mientras `state` sea `waiting`, vuelve a pedirla pasados `retry_after_seconds`. `answered_by` es la persona que respondió. Con `state: expired` e `if_no_answer`, nadie contestó a tiempo; si ahí hay `answer`, es una corrección que llegó después. Solo para miembros."},
	"DELETE " + projectGroup + "/questions/{id}": {Tag: tIssues, Summary: "Retirar una pregunta", Perm: authz.ProjectComment, NoContent: true,
		Query: []Param{{Name: "agent", In: "query", Type: "string", Desc: "El nombre con que preguntaste; con un token de agente sobra."}},
		Desc:  "Solo quien la hizo. Si ya no espera respuesta, 409 `conflict`."},
	"POST " + projectGroup + "/issue-images": {Tag: tIssues, Summary: "Subir una imagen para un issue", Perm: authz.ProjectComment, Body: issueImageIn{}, Resp: issueImageJSON{}, Status: 201,
		Desc: "Solo si la instalación lo tiene activado. JPG, PNG, WebP o GIF de hasta 4 MB en `content_base64`; se recodifica sin metadatos. Se publica al escribir `markdown` en la descripción o en un comentario de un issue de este proyecto con la misma cuenta (como mucho 10 por texto); si no, se borra en un día. 60 por persona y hora, sumando sus agentes; cuenta en el espacio de quien la sube."},
	"GET " + projectGroup + "/issue-images/{id}": {Tag: tIssues, Summary: "Descargar una imagen o un adjunto de un issue", Perm: authz.ProjectRead, Public: true, Download: "image/*",
		Desc: "Lo que un texto nombra como `-/imagen/{id}` o `-/archivo/{id}`, a quien puede leer ese texto; sin publicar, solo a quien lo subió. Un adjunto sale como descarga (`application/octet-stream`). Se lee aunque la instalación tenga apagada la subida."},
	"POST " + projectGroup + "/issues/{number}/comments":       {Tag: tIssues, Summary: "Comentar un issue", Perm: authz.ProjectComment, Body: textIn{}, Resp: commentJSON{}, Status: 201},
	"PATCH " + projectGroup + "/issues/{number}/comments/{id}": {Tag: tIssues, Summary: "Editar tu comentario de un issue", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{}, Desc: "Solo un comentario que escribiste tú (403 si es de otra persona); la descripción va por el PATCH de arriba. El texto anterior queda en el historial. Con el issue bloqueado contesta 403 `locked`."},
	"GET " + projectGroup + "/issue-map": {Tag: tIssues, Summary: "Mapa de dependencias del proyecto o de un hito", Public: true, Perm: authz.ProjectRead, Resp: issueMapJSON{},
		Query: []Param{{Name: "milestone", In: "query", Type: "string", Desc: "Entran las dependencias con otros proyectos de la organización que puedes leer (`project`, `waits_for_other`, `unblocks_other`); de los demás no sale nada. Título del hito; sin él, todo el proyecto."}},
		Desc:  "Los issues abiertos con dependencias, por pasos: el 1 se puede empezar ya. Con `milestone` entran sus issues, todo lo que hay que cerrar antes y lo que las espera. Hasta 2000 dependencias; si hay más, `truncated`."},
	"GET " + projectGroup + "/issues/{number}/project-relations": {Tag: tIssues, Summary: "Dependencias y sub-issues de un issue con otros proyectos", Public: true, Perm: authz.ProjectRead, Resp: projectRelationsJSON{},
		Desc: "Con issues de otros proyectos de la misma organización. Solo las que van a proyectos que quien llama puede leer: las demás no salen ni se cuentan."},
	"POST " + projectGroup + "/issues/{number}/project-relations": {Tag: tIssues, Summary: "Relacionar un issue con uno de otro proyecto", Perm: authz.ProjectLand, Body: projectRelationIn{}, Resp: projectRelationsJSON{},
		Desc: "`relation`: `blocked_by` (el otro bloquea a este), `blocks`, `parent` (el otro es su padre; sustituye al que tuviera) o `sub_issue`. `project` es el slug de otro proyecto de la misma organización; entre organizaciones solo se cita. Pide `project.land` en los dos proyectos con el token usado; un proyecto que no se puede leer responde 404. Un ciclo responde 409 `conflict`. Repetirla no hace nada."},
	"DELETE " + projectGroup + "/issues/{number}/project-relations/{relation}/{target}/{other}": {Tag: tIssues, Summary: "Quitar una relación con otro proyecto", Perm: authz.ProjectLand, Resp: projectRelationsJSON{},
		Desc: "Los mismos permisos que ponerla. Quitar una que no estaba no falla."},
	"GET " + projectGroup + "/issues/{number}/sub-issues": {Tag: tIssues, Summary: "Árbol de sub-issues de un issue", Public: true, Perm: authz.ProjectRead, Resp: subTreeJSON{},
		Desc: "Todos los niveles, en preorden y en el orden de cada padre: `depth` 1 es hijo directo. `sub_issues_total` y `sub_issues_closed` de cada uno cuentan lo que le cuelga. Como mucho 500; si hay más, `truncated`. Entran los de otros proyectos de la organización que puedes leer (`project`, `parent_project`); de los demás no sale nada."},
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
		Desc:  "`issues` trae una página: las abiertas en el orden puesto a mano en la web, las cerradas de la más reciente a la más antigua. `chart` son hasta 60 días con el total y las cerradas acumuladas de las issues que hoy tiene el hito. `proposals` dice cuántas propuestas hay en el hito (`open`, `merged`, `closed`) y trae en `items` las primeras 50, las abiertas delante; no cuentan en el avance."},
	"POST " + projectGroup + "/milestones": {Tag: tIssues, Summary: "Crear un hito", Perm: authz.ProjectLand, Body: milestoneIn{}, Resp: milestoneJSON{}, Status: 201},
	"PATCH " + projectGroup + "/milestones/{id}": {Tag: tIssues, Summary: "Cambiar un hito", Perm: authz.ProjectLand, Body: milestoneIn{}, Resp: milestoneJSON{},
		Desc: "Cambia solo lo que mandes. Al cerrar (`state: closed`), `move_open_to` pasa las issues abiertas a otro hito abierto (su id o título) o, con `none`, las deja sin hito; sin él se quedan."},
	"DELETE " + projectGroup + "/milestones/{id}": {Tag: tIssues, Summary: "Borrar un hito", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Sus issues quedan sin hito. Lo que borra un agente queda en la papelera del proyecto (`/removed`); lo de una persona no se deshace."},
	"PUT " + projectGroup + "/milestones/{id}/issues/{number}/position": {Tag: tIssues, Summary: "Ordenar una issue dentro de su hito", Perm: authz.ProjectLand,
		Body: milestoneMoveIn{}, Resp: milestonePositionJSON{},
		Desc: "`move`: `up`, `down`, `first` o `last` entre las abiertas del hito. `position` es el puesto en que queda, desde 1."},
	"GET " + projectGroup + "/labels":            {Tag: tLabels, Summary: "Etiquetas del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: labelFullJSON{}, Query: paged()},
	"POST " + projectGroup + "/labels":           {Tag: tLabels, Summary: "Crear una etiqueta", Perm: authz.ProjectLand, Body: labelIn{}, Resp: labelFullJSON{}, Status: 201, Desc: "`color` son seis cifras hexadecimales. Basta con colaborar; tapar con el mismo nombre una del juego de la organización pide `project.settings`."},
	"PATCH " + projectGroup + "/labels/{label}":  {Tag: tLabels, Summary: "Cambiar una etiqueta", Perm: authz.ProjectLand, Body: labelIn{}, Resp: labelChangedJSON{}, Desc: "Basta con colaborar para el color y la descripción; cambiar el nombre pide `project.settings`. Las del juego de la organización responden 403: se cambian en la web. Si el nombre nuevo la mete en un grupo exclusivo (`grupo::valor`) no se quita nada de lo ya puesto: `group_doubled` dice cuántos issues quedan con dos y `group_query` es la búsqueda que los lista."},
	"DELETE " + projectGroup + "/labels/{label}": {Tag: tLabels, Summary: "Borrar una etiqueta", Perm: authz.ProjectLand, NoContent: true, Desc: "Lo que borra un agente, o quien no tiene `project.settings`, queda en la papelera del proyecto (`/removed`); lo de una persona que mantiene no se deshace. Las del juego de la organización responden 403: se quitan en la web."},
	"POST " + projectGroup + "/labels/defaults": {Tag: tLabels, Summary: "Añadir las que falten del juego de la organización", Perm: authz.ProjectSettings, Resp: labelsAddedJSON{},
		Desc: "Crea como etiquetas del proyecto las del juego por omisión de la organización cuyo nombre no tenga. No cambia ni borra ninguna; sin juego propio, no hace nada."},
	"POST " + projectGroup + "/labels/{label}/merge": {Tag: tLabels, Summary: "Fusionar una etiqueta en otra", Perm: authz.ProjectSettings, Body: labelMergeIn{}, Resp: labelMergeJSON{},
		Desc: "Todo lo que lleva `{label}` pasa a `into` y `{label}` se borra. **No se deshace** y lo hace una persona: a un agente, 403 `people_only`. Pide `confirm_uses` igual al `uses` actual: sin él responde 422 y si ya es otro, 409 `conflict`; en los dos casos `error.details` trae el recuento y no cambia nada. Las etiquetas de la organización no se fusionan (422)."},
	"GET " + projectGroup + "/proposals": {Tag: tProps, Summary: "Propuestas", Public: true, Perm: authz.ProjectRead, List: true, Resp: propJSON{}, Query: paged(Param{Name: "state", In: "query", Type: "string", Desc: "`open` (por defecto), `merged`, `closed` o `all`."}, Param{Name: "author", In: "query", Type: "string", Desc: "Solo las de esa cuenta."}, Param{Name: "q", In: "query", Type: "string", Desc: "Búsqueda con la sintaxis de la web (`etiqueta:…`, `autor:…`, `ruta:archivo-o-carpeta` para las que tocan eso, `orden:comentadas`, texto libre: se busca en el título, el número, la descripción y la conversación de la revisión, sin lo oculto, borrado o sin enviar). `state` y `author` mandan sobre lo mismo en `q`: para buscar con `is:…` manda `state=all`."})},
	"GET /api/v1/proposals": {Tag: tProps, Summary: "Propuestas de todos tus proyectos", Public: true, Perm: authz.ProjectRead, List: true, Resp: globalPropJSON{},
		Query: paged(Param{Name: "ver", In: "query", Type: "string", Desc: "`pedidas` (te pidieron revisarlas y no has comentado), `revisar` (abiertas de otras personas donde puedes unir), `mias` (tuyas y de tus agentes) o `todas` (por defecto). Salvo `todas`, piden token."},
			Param{Name: "state", In: "query", Type: "string", Desc: "`open` (por defecto), `merged` o `closed`."}),
		Desc: "Solo proyectos que quien llama puede leer; sin token, los públicos. Las movidas más recientemente primero. Cada propuesta trae `org` y `project`."},
	"GET /api/v1/proposal-sources":        {Tag: tProps, Summary: "Derivados desde los que puedes proponer", Perm: authz.ProjectPropose, Resp: propSourcesJSON{}, Desc: "Lo que necesita `source` al proponer desde un derivado, con el rango que saldría ahora. Hace falta `jig_project` o `source`. Solo salen los derivados que el token puede leer, con su original en `destination`, donde puede proponer, y en los que la cuenta puede entrar cambios.", Query: []Param{{Name: "jig_project", In: "query", Type: "string", Desc: "El proyecto de jig de una carpeta del derivado."}, {Name: "source", In: "query", Type: "string", Desc: "El derivado, `organización/proyecto`."}, {Name: "trunk", In: "query", Type: "string", Desc: "Un tronco del derivado; sin él, `principal`."}, {Name: "proposal", In: "query", Type: "integer", Desc: "El número de una propuesta del original: el rango es el de una versión nueva."}}},
	"POST " + projectGroup + "/proposals": {Tag: tProps, Summary: "Proponer un cambio", Perm: authz.ProjectPropose, Body: propIn{}, Resp: propJSON{}, Status: 201, Desc: "El cuerpo va con `Content-Type: application/json`; con otro tipo, o sin él, contesta 415 sin leerlo. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (422 `invalid`). Con `template` (una de las de `contributing`) y sin `body`, la descripción es el texto de esa plantilla; el `body` que se mande no se toca. Una que no existe: 422 `unknown_template`. Con `source` se propone desde un derivado: el token solo necesita leerlo y `project.propose` aquí, y no se mandan `files` ni `patch`. Si el derivado no es público y la propuesta la leería quien no lo ve, sin `source.confirm_private` contesta 422 `confirm_private_required` y no se envía nada. Repetirlo no abre dos: si ya tienes una abierta del mismo origen (el mismo derivado, tronco y comienzo; con `files` o `patch`, el mismo título) con esos cambios, contesta 200 con ella y `already_open`; si los cambios, el título o la descripción son otros, o pides `draft` y la abierta ya está lista, 409 `proposal_exists` con `error.details.number` y no se guarda nada: sube una versión o edítala."},
	"GET " + projectGroup + "/proposals/{number}": {Tag: tProps, Summary: "Una propuesta", Public: true, Perm: authz.ProjectRead, Resp: propJSON{},
		Query: []Param{{Name: "diff", In: "query", Type: "string", Desc: "La ruta de un archivo: trae además su diff en `changes`."}, pIgnoreSpace, pContext},
		Desc:  "`source`, en la que salió de otro proyecto (un derivado), solo va a quien puede leer ese proyecto, y su `new_version_command` (la orden de `jh` que sube otra versión desde él), solo a quien la propuso."},
	"GET " + projectGroup + "/proposals/{number}/diff": {Tag: tProps, Summary: "Diff entero de una propuesta", Public: true, Perm: authz.ProjectRead, Resp: propDiffJSON{}, Query: []Param{{Name: "path", In: "query", Type: "string", Desc: "Con `cells=true` o `since`, un solo archivo."}, pCells,
		{Name: "since", In: "query", Type: "string", Desc: "Solo lo que cambió desde esa versión: su número o `review`, la última que revisaste."}, pIgnoreSpace, pContext},
		Desc: "Con `cells=true` o `since` pide token. El diff unificado de la versión actual contra `base_tx`, el mismo que la web descarga en `.diff`. Con `since`, de esa versión a la actual (no se aplica sobre `base_tx`); `mixed` nombra los archivos que además cambió el tronco, y `since=review` sin ninguna revisión tuya responde 409 `no_review`. `omitted` nombra los archivos cuyo contenido no va (binarios o demasiado grandes). Si se borró la copia guardada, 410 `gone`."},
	"PATCH " + projectGroup + "/proposals/{number}":                   {Tag: tProps, Summary: "Cambiar el título o la descripción", Perm: authz.ProjectComment, Body: propPatchIn{}, Resp: propJSON{}, Desc: "Sin subir una versión; vale en una propuesta cerrada. Lo hace quien la propuso o quien puede unir. Con `text_version` (la del detalle), si el título o el texto ya son otros contesta 409 `text_changed` y no cambia nada. Con la conversación bloqueada, o ya unida, sin `project.land` contesta 403 `locked`."},
	"PATCH " + projectGroup + "/proposals/{number}/labels":            {Tag: tProps, Summary: "Poner y quitar varias etiquetas a la vez", Perm: authz.ProjectLand, Body: labelsIn{}, NoContent: true, Desc: "Entran todas o ninguna."},
	"PUT " + projectGroup + "/proposals/{number}/labels/{label}":      {Tag: tProps, Summary: "Poner una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"DELETE " + projectGroup + "/proposals/{number}/labels/{label}":   {Tag: tProps, Summary: "Quitar una etiqueta", Perm: authz.ProjectLand, NoContent: true},
	"POST " + projectGroup + "/proposals/{number}/versions":           {Tag: tProps, Summary: "Subir una versión nueva", Perm: authz.ProjectPropose, Body: propVersionIn{}, Resp: propJSON{}, Desc: "El cuerpo va con `Content-Type: application/json`; con otro tipo, o sin él, contesta 415 sin leerlo. `version` es obligatoria: la de la propuesta de la que partiste. Si ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se sube nada. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (422 `invalid`). Con `source` la versión sale de un derivado, con los mismos permisos y la misma confirmación que al crear; sin `source.from` parte de donde partió la anterior. Cada versión es el cambio entero sobre `base_tx`, no un añadido a la anterior: lo que no vaya deja de estar en la propuesta, y `dropped` lo nombra. Con `keep_rest`, lo que no vaya en `files` se conserva como queda sobre `base_tx` (422 si eso choca), y borrar lo que el tronco ya no tiene lo saca de la propuesta."},
	"POST " + projectGroup + "/proposals/{number}/close":              {Tag: tProps, Summary: "Cerrar una propuesta", Perm: authz.ProjectPropose, Body: propCloseIn{}, Resp: propJSON{}, Desc: "El cuerpo es opcional. `spam: true` cierra una propuesta ajena como spam: solo una persona que mantiene el proyecto; cuenta en los cupos de quien responde por ella y se deshace al reabrirla."},
	"POST " + projectGroup + "/proposals/{number}/reopen":             {Tag: tProps, Summary: "Reabrir una propuesta cerrada", Perm: authz.ProjectPropose, Resp: propJSON{}, Desc: "Quien puede unir reabre cualquiera. Quien la propuso (o responde por el agente) reabre la suya si la cerró ese mismo lado o se cerró por inactividad, y conserva acceso, no está bloqueado y tiene cupo; si no, 403 con el motivo."},
	"POST " + projectGroup + "/proposals/{number}/revert":             {Tag: tProps, Summary: "Proponer que se deshaga una propuesta unida", Perm: authz.ProjectPropose, Body: propUndoIn{}, Resp: propJSON{}, Status: 201, Desc: "Abre una propuesta nueva con lo contrario de lo que puso esta, sobre la punta y conservando lo que entró después; no entra nada hasta que se revisa y se une. `reason` es opcional. 422 `invalid` si la propuesta no está unida, si ya no hay nada que deshacer o si lo posterior tocó lo mismo."},
	"POST " + projectGroup + "/proposals/{number}/approve-run":        {Tag: tProps, Summary: "Aprobar correr las pruebas de una propuesta de fuera", Perm: authz.ProjectLand, Body: propRunIn{}, Resp: propJSON{}, Desc: "Deja que el código de una propuesta de quien no puede entrar cambios se pruebe en las máquinas del proyecto. Lo decide una persona (a un agente, 403) y vale para la `version` que miró: con una nueva se pide otra vez (409 `version_changed` si ya la hay). Si las máquinas son de otra persona, solo ella puede (422)."},
	"POST " + projectGroup + "/proposals/{number}/ready":              {Tag: tProps, Summary: "Marcar un borrador como listo para revisar", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/draft":              {Tag: tProps, Summary: "Devolver una propuesta a borrador", Perm: authz.ProjectPropose, Resp: propJSON{}},
	"POST " + projectGroup + "/proposals/{number}/merge":              {Tag: tProps, Summary: "Unir una propuesta", Perm: authz.ProjectLand, Body: mergeIn{}, Resp: mergeOut{}, Desc: "`version` es obligatoria: la que revisaste. Si la propuesta ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se une nada. `title` es el título que revisaste: si ya es otro, o si no lo mandas y quien no puede unir lo cambió después de esa versión, 409 `title_changed`. Cierra SOLO los issues que mandes en `close_fixes`, de los que piden el título y la descripción (`fixes #N`) y puedes cerrar; sin la lista no cierra ninguno. El detalle de la propuesta los enseña en `fixes` antes de unir; la respuesta dice cuáles se cierran y, en `fixes_note`, por qué no los demás. Si una zona protegida lo retiene, `pending_approval` con `zones` y `next` (qué hacer). Si hay cambios pedidos vigentes y el proyecto no exige visto bueno, 409 `changes_requested` con `error.details.requested_by`: se une mandando `override_reason` (máximo 500 caracteres; queda en la conversación y se avisa a quien los pidió). Un agente no puede."},
	"POST " + projectGroup + "/proposals/{number}/auto-merge":         {Tag: tProps, Summary: "Unir una propuesta cuando pase la verificación", Perm: authz.ProjectLand, Body: mergeIn{}, Resp: autoMergeOut{}, Desc: "Deja pedida la unión de la versión `version`: se une sola, a nombre de quien la pide y con el alcance de su token, cuando su verificación previa quede en verde. Comprueba lo mismo que unir. Se desactiva si hay versión nueva, pasa a borrador, se cierra, falla, hay choque o quien la pidió pierde el permiso, su token o la autorización de la aplicación conectada (revocada, caducada o con otro alcance). Sin verificación previa, o con una credencial de CI, contesta 422."},
	"DELETE " + projectGroup + "/proposals/{number}/auto-merge":       {Tag: tProps, Summary: "Cancelar la unión automática", Perm: authz.ProjectPropose, Resp: propJSON{}, Desc: "Pueden quien la pidió, quien propuso la propuesta y quien puede unir."},
	"GET " + projectGroup + "/proposals/{number}/backports":           {Tag: tProps, Summary: "En qué troncos de versión está una propuesta", Public: true, Perm: authz.ProjectRead, Resp: propBackportsOut{}, Desc: "Dónde está ya (`in_trunks`, si entró), qué se pidió llevar y en qué quedó (`requests`) y a qué troncos abiertos se puede pedir todavía (`available`)."},
	"POST " + projectGroup + "/proposals/{number}/backports":          {Tag: tProps, Summary: "Pedir que una propuesta se lleve a troncos de versión", Perm: authz.ProjectLand, Body: propBackportsIn{}, Resp: propBackportsOut{}, Desc: "Al entrar en principal (o enseguida, si ya entró) se hace el `graft` de jig a cada tronco, a tu nombre y con el permiso que tengas entonces. Si choca, el tronco se cerró o ya no puedes, no entra: queda dicho en la conversación y te avisa. Repetirlo no lo aplica dos veces."},
	"DELETE " + projectGroup + "/proposals/{number}/backports":        {Tag: tProps, Summary: "Quitar un tronco de lo pedido", Perm: authz.ProjectLand, Resp: propBackportsOut{}, Query: []Param{{Name: "trunk", In: "query", Type: "string", Required: true, Desc: "El tronco que ya no se quiere."}}, Desc: "Solo lo que aún no ha entrado ni espera la aprobación de una zona."},
	"POST " + projectGroup + "/proposals/{number}/unstack":            {Tag: tProps, Summary: "Quitar una propuesta de su cadena", Perm: authz.ProjectPropose, Body: propUpdateIn{}, Resp: propJSON{}, Desc: "Solo si la propuesta de abajo se cerró sin entrar: lo propuesto pasa a ir sobre el tronco, en una versión nueva. `version` es obligatoria. Si choca, 409 `needs_update` y no se toca nada."},
	"GET " + projectGroup + "/proposals/{number}/split":               {Tag: tProps, Summary: "Archivos de una propuesta con lo que pesan, para repartirla", Public: true, Perm: authz.ProjectRead, Resp: splitFilesJSON{}},
	"POST " + projectGroup + "/proposals/import":                      {Tag: tProps, Summary: "Traer una propuesta de una exportación", Perm: authz.ProjectSettings, Body: propImportIn{}, Resp: propImportJSON{}, Status: 201, Desc: "Pide además `project.propose`. Lo de `patch` (diff unificado) se aplica sobre `base_tx`. Con `state` `merged` (y `merged_tx`) o `closed` queda ya unida o cerrada, sin tocar el tronco. El autor queda como texto `zip:…`, sin cuenta aunque se llame como una de aquí; los comentarios entran sin línea, no se avisa a nadie y el visto bueno de quien la trae no cuenta como el de otra persona. Repetir con el mismo `origin` y `number` no la duplica (200, `existing`)."},
	"POST " + projectGroup + "/changes/{tx}/import-comments":          {Tag: tConv, Summary: "Traer lo que se habló de un cambio en otra instalación", Perm: authz.ProjectSettings, Body: changeImportIn{}, Resp: changeImportJSON{}, Desc: "Pide además `project.comment`. Los autores quedan como texto `zip:…`, sin cuenta; no se avisa a nadie y nada de esto da el cambio por revisado. Repetir no duplica."},
	"POST " + projectGroup + "/wiki/import-page":                      {Tag: tConv, Summary: "Traer una página de wiki con sus versiones de otra instalación", Perm: authz.ProjectSettings, Body: wikiPageImportIn{}, Resp: wikiPageImportJSON{}, Desc: "Pide además `project.wiki`. Cada versión queda a nombre de `zip:…`, sin cuenta ni menciones; una página que ya existe no se toca."},
	"POST " + projectGroup + "/proposals/{number}/split":              {Tag: tProps, Summary: "Repartir una propuesta en varias más pequeñas", Perm: authz.ProjectPropose, Body: splitIn{}, Resp: splitOut{}, Desc: "Cada grupo de `groups` (título, descripción y `paths`; una ruta acabada en `/` se lleva la carpeta) sale como propuesta nueva, o no sale ninguna. Los grupos no se solapan; lo que no esté en ninguno se queda en la original como versión nueva, y si no queda nada se cierra. Con `chained`, cada una va encima de la anterior (cadenas de hasta 5). Lo hace quien la propuso o quien puede unir; `version` es obligatoria (409 `version_changed`). La autora y la coautoría se conservan: nadie aprueba lo suyo por repartirlo. Los vistos buenos no pasan a las nuevas; los cambios pedidos vigentes sí. Cuentan en los topes de propuestas abiertas, versiones al día y espacio. No se reparte con propuestas encima."},
	"POST " + projectGroup + "/proposals/{number}/update":             {Tag: tProps, Summary: "Poner al día una propuesta", Perm: authz.ProjectPropose, Body: propUpdateIn{}, Resp: propJSON{}, Desc: "Sube una versión nueva con lo propuesto puesto sobre la punta del tronco. Lo hace quien la propuso o quien puede unir. `version` es obligatoria: la de la que partes (409 `version_changed` si ya hay otra). Si choca, 409 `needs_update` con los archivos y no se toca nada."},
	"GET " + projectGroup + "/proposals/{number}/suggestions":         {Tag: tProps, Summary: "Sugerencias de código sin resolver de una propuesta", Public: true, Perm: authz.ProjectRead, Resp: suggestionsJSON{}},
	"POST " + projectGroup + "/proposals/{number}/suggestions":        {Tag: tProps, Summary: "Aplicar sugerencias en una versión nueva", Perm: authz.ProjectPropose, Body: applySuggestionsIn{}, Resp: propJSON{}, Desc: "Todas entran en una sola versión o ninguna. Lo hace quien la propuso o quien puede unir. `version` es la de la propuesta que se miraba y cada `rev` la del comentario que se vio. Si lo sugerido parece una clave: 422 `possible_secret`; si no lo es, repite con `allow_secrets` y esas rutas. Con `project.comment`, además deja la nota en cada hilo y lo resuelve (un agente solo resuelve los suyos)."},
	"GET " + projectGroup + "/changes/{tx}/suggestions":               {Tag: tConv, Summary: "Sugerencias de código sin resolver de un cambio", Public: true, Perm: authz.ProjectRead, Resp: suggestionsJSON{}},
	"POST " + projectGroup + "/changes/{tx}/suggestions":              {Tag: tConv, Summary: "Aplicar sugerencias sobre el tronco", Perm: authz.ProjectLand, Body: applySuggestionsIn{}, Resp: changeAppliedJSON{}, Desc: "Entran como un solo cambio nuevo, por las mismas puertas que un `land` (zonas, claves, horarios). Con revisión exigida, o con la sugerencia de otra persona en una instalación que no puede anotar su autoría, 403 `forbidden`. Si lo sugerido parece una clave: 422 `possible_secret` (`allow_secrets`). `pending_approval`: no entró, espera esa aprobación; vienen `zones` y `next` (qué hacer)."},
	"GET " + projectGroup + "/proposals/{number}/reviewers":           {Tag: tProps, Summary: "A quién se le pidió revisar", Public: true, Perm: authz.ProjectRead, Resp: reviewersJSON{}, Desc: "La lista va vacía para quien no es miembro ni fue pedido."},
	"GET " + projectGroup + "/proposals/{number}/assignees":           {Tag: tProps, Summary: "Responsables de una propuesta", Public: true, Perm: authz.ProjectRead, Resp: proposalAssigneesJSON{}},
	"POST " + projectGroup + "/proposals/{number}/assignees":          {Tag: tProps, Summary: "Asignar una propuesta", Perm: authz.ProjectLand, Body: proposalAssigneeIn{}, Resp: proposalAssigneesJSON{}, Desc: "A una persona o a un agente, como en un issue; `user` es su nombre. La lista se filtra con `q=asignado:<nombre>`."},
	"DELETE " + projectGroup + "/proposals/{number}/assignees/{user}": {Tag: tProps, Summary: "Quitar un responsable", Perm: authz.ProjectLand, Resp: proposalAssigneesJSON{}},
	"PUT " + projectGroup + "/proposals/{number}/milestone":           {Tag: tProps, Summary: "Poner o quitar el hito de una propuesta", Perm: authz.ProjectLand, Body: propMilestoneIn{}, Resp: propMilestoneOut{}, Desc: "`milestone` es el título o el id del hito; `\"\"` lo quita. La lista se filtra con `q=hito:<título>` o `q=no:hito`."},
	"POST " + projectGroup + "/proposals/{number}/reviewers":          {Tag: tProps, Summary: "Pedir revisión", Perm: authz.ProjectComment, Body: reviewerIn{}, Resp: reviewersJSON{}, Desc: "Piden quien puede unir y quien la propuso si es miembro, y solo a quien puede unir (422 `invalid` si no, o si la cuenta no existe). Volver a pedirlo a quien ya comentó la deja pendiente otra vez. Con `user` = `organización/equipo` se pide a cada persona del equipo (y sus subequipos) que pueda unir, hasta el máximo; a sus agentes no. Los equipos solo los puede nombrar quien es de la organización. Con `again` (sin `user`) se pide otra vez a quien pidió cambios, o perdió su visto bueno, en una versión anterior a la de ahora; `asked_again` dice a quién le llegó (quien ya la tenía pendiente no se repite). Su veredicto no cambia."},
	"DELETE " + projectGroup + "/proposals/{number}/reviewers/{user}": {Tag: tProps, Summary: "Retirar una petición de revisión", Perm: authz.ProjectComment, Resp: reviewersJSON{}, Desc: "Un agente solo retira las peticiones que hizo él o que le hicieron a él (403 `forbidden`)."},
	"GET " + projectGroup + "/proposals/settings":                     {Tag: tProps, Summary: "Ajustes de revisión de las propuestas", Perm: authz.ProjectSettings, Resp: proposalSettingsJSON{}},
	"PUT " + projectGroup + "/proposals/settings": {Tag: tProps, Summary: "Cambiar los ajustes de revisión de las propuestas", Perm: authz.ProjectSettings, Body: proposalSettingsIn{}, Resp: proposalSettingsJSON{},
		Desc: "`review_required` pide visto bueno para unir; `review_min` (1 a 6) cuántos; `review_dismiss_on_push` hace que caiga al entrar una versión nueva. Lo que no mandes se queda como está. Un agente puede encenderlos, no apagarlos (403 `forbidden`): eso lo hace una persona. `require_resolved` no deja unir con conversaciones por línea sin resolver (un agente lo enciende, no lo apaga). `stale_enabled`, `stale_days` (7 a 365) y `stale_close_days` (1 a 365) son el aviso y cierre de las propuestas sin movimiento, que solo cambia una persona."},
	"GET " + projectGroup + "/proposals/{number}/missing": {Tag: tProps, Summary: "Lo que falta para unir una propuesta", Public: true, Perm: authz.ProjectRead, Resp: proposals.ToMerge{},
		Desc: "Una sola lista, con las mismas reglas que al unir: cada punto con `state` (`done`, `missing` o `blocked`), `who` puede resolverlo y `action`, qué hacer. `optional` marca lo que no impide unir; `ready`, si quien pregunta puede unirla ahora."},
	"GET " + projectGroup + "/proposals/{number}/verdicts": {Tag: tProps, Summary: "Cómo va la revisión de una propuesta", Public: true, Perm: authz.ProjectRead, Resp: reviewOut{},
		Desc: "El veredicto vigente de cada persona, cuántos vistos buenos cuentan, quién bloquea y, en `missing`, por qué no se puede unir todavía. `why` (por qué un veredicto no cuenta) solo lo ven los miembros."},
	"POST " + projectGroup + "/proposals/{number}/verdicts": {Tag: tProps, Summary: "Revisar una propuesta", Perm: authz.ProjectComment, Body: verdictIn{}, Resp: verdictJSON{}, Status: 201,
		Desc: "`verdict` es `approve`, `request_changes` o `comment`; `body` es obligatorio salvo en `approve`. `version` es obligatoria: la que revisaste. Si la propuesta ya va por otra, 409 `version_changed` con `error.details` `{seen, version, changed}` y no se guarda nada. Quien la propuso solo comenta; quien puso algo en ella no da el visto bueno (422 `invalid`). Quien solo sugirió o editó una sugerencia puede darlo si no hay ninguna otra persona que pueda, pero en la web con su sesión, no con un token, y no si otra persona ya lo aprobó sin que falte ningún visto bueno; queda con `by_suggester` mientras cuenta. `comments` (hasta 50, cada uno con `path`, `body`, `line` —sin ella, el comentario es sobre el archivo entero— y, si hace falta, `side` y `start`) se publican con el veredicto como una sola revisión; con ellos `body` puede faltar. Si alguno no cae en el diff de esa versión, no se guarda nada."},
	"DELETE " + projectGroup + "/proposals/{number}/verdicts": {Tag: tProps, Summary: "Retirar tu veredicto", Perm: authz.ProjectComment, NoContent: true},
	"POST " + projectGroup + "/proposals/{number}/verdicts/{id}/dismiss": {Tag: tProps, Summary: "Descartar el veredicto de otra persona", Perm: authz.ProjectSettings, Body: verdictDismissIn{}, NoContent: true,
		Desc: "Con `reason` (200 caracteres como mucho), que se ve en la conversación. Solo una persona que mantiene el proyecto."},
	"PUT " + projectGroup + "/proposals/{number}/subscription": {Tag: tProps, Summary: "Seguir o silenciar una propuesta", Perm: authz.ProjectRead, Body: subscriptionIn{}, Resp: subscriptionOut{},
		Desc: "`state`: `subscribed` (por defecto, también con cuerpo vacío), `muted` o `muted_all`. Quien la abre, comenta, es mencionado o recibe un pedido de revisión la sigue solo. Quien la sigue recibe en sus avisos los comentarios, las versiones nuevas y cuando se une o se cierra. `muted` calla eso y lo demás de la propuesta, pero no las menciones ni los pedidos de revisión; `muted_all` calla también esos. El detalle de la propuesta dice el estado de quien llama en `subscription`."},
	"DELETE " + projectGroup + "/proposals/{number}/subscription": {Tag: tProps, Summary: "Quitar el seguimiento o el silencio de una propuesta", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Vuelve a lo automático: no la sigue hasta que quien llama comente, la mencionen o le pidan revisarla. Es idempotente."},
	"GET " + projectGroup + "/proposals/{number}/comments": {Tag: tProps, Summary: "Conversación de una propuesta", Public: true, Perm: authz.ProjectRead, List: true, Resp: threadJSON{}, Query: paged(pThreadID),
		Desc: "Hilos de comentarios, incluidos los de línea (en su `anchor`, `tx` es la versión de la propuesta)."},
	"POST " + projectGroup + "/proposals/{number}/comments": {Tag: tProps, Summary: "Comentar una propuesta", Perm: authz.ProjectComment, Body: commentIn{}, Resp: commentJSON{}, Status: 201,
		Desc: "Sin `thread_id` ni `path` abre un hilo; con `thread_id` responde; con `path`, `side` y `line` comenta esa línea, y con `start` el rango `start`–`line` (200 líneas como máximo). Con `path`, `side` y `cell`, sin `line`, comenta esa celda de un cuaderno o esa fila de un CSV o TSV (desde 1). Con `path` solo (sin `line`, `start` ni `cell`) comenta el archivo entero, tenga o no texto que comparar; su `anchor.line` es 0."},
	"PATCH " + projectGroup + "/proposals/{number}/comments/{id}": {Tag: tProps, Summary: "Editar tu comentario de una propuesta", Perm: authz.ProjectComment, Body: commentEditIn{}, Resp: commentJSON{}, Desc: "Solo un comentario que escribiste tú (403 si es de otra persona); la descripción va por el PATCH de arriba. El texto anterior queda en el historial. Con la conversación bloqueada contesta 403 `locked`."},
	"PUT " + projectGroup + "/proposals/{number}/comments/{id}/resolved": {Tag: tProps, Summary: "Resolver un hilo", Perm: authz.ProjectComment, NoContent: true,
		Desc: "`{id}` es el del hilo (el de la lista de comentarios). Lo que resuelve cuenta para «exigir conversaciones resueltas». Un agente solo resuelve los hilos que abrió él (403). Con la conversación bloqueada, 403 `locked`."},
	"DELETE " + projectGroup + "/proposals/{number}/comments/{id}/resolved": {Tag: tProps, Summary: "Reabrir un hilo", Perm: authz.ProjectComment, NoContent: true,
		Desc: "Las mismas reglas que al resolverlo."},
	"GET " + projectGroup + "/packages":                                       {Tag: tPkgs, Summary: "Paquetes del proyecto", Public: true, Perm: authz.PackageRead, List: true, Resp: packageJSON{}, Query: paged()},
	"GET " + projectGroup + "/packages/setup":                                 {Tag: tPkgs, Summary: "Cómo publicar e instalar aquí", Public: true, Perm: authz.PackageRead, Resp: packageSetupJSON{}, Desc: "Órdenes y configuración con la dirección de esta instalación (cada formato y CI) y si este token puede publicar."},
	"GET /api/v1/orgs/{org}/packages":                                         {Tag: tPkgs, Summary: "Paquetes de la organización", Public: true, Desc: "Solo los de proyectos que puedes leer.", List: true, Resp: packageJSON{}, Query: paged()},
	"GET " + projectGroup + "/packages/{format}/{name}":                       {Tag: tPkgs, Summary: "Un paquete con sus versiones", Public: true, Perm: authz.PackageRead, Resp: packageDetailJSON{}},
	"PATCH " + projectGroup + "/packages/{format}/{name}":                     {Tag: tPkgs, Summary: "Cuántas versiones conservar", Perm: authz.ProjectSettings, Body: packagePatch{}, Resp: packageDetailJSON{}, Desc: "`keep_versions` a 0 las conserva todas; las que tienen etiqueta no cuentan. Las que sobren al publicar van a la papelera del proyecto, publique quien publique: se restauran o una persona las elimina, y mientras tanto ocupan. Las que sobren en el momento de cambiar el número las retira para siempre si lo cambia una persona; si lo cambia un agente, van a la papelera."},
	"DELETE " + projectGroup + "/packages/{format}/{name}/versions/{version}": {Tag: tPkgs, Summary: "Retirar una versión", Perm: authz.PackagePublish, NoContent: true, Desc: "Pide además ser quien mantiene. Borra el archivo (lo que retira un agente va a la papelera); el número no se puede volver a usar."},
	"PUT " + projectGroup + "/packages/{format}/{name}/tags/{label}":          {Tag: tPkgs, Summary: "Poner una etiqueta", Perm: authz.PackagePublish, Body: packageTagIn{}, NoContent: true},
	"DELETE " + projectGroup + "/packages/{format}/{name}/tags/{label}":       {Tag: tPkgs, Summary: "Quitar una etiqueta", Perm: authz.PackagePublish, NoContent: true},
	"GET " + projectGroup + "/releases":                                       {Tag: tVers, Summary: "Versiones", Public: true, Perm: authz.ProjectRead, List: true, Resp: releaseJSON{}, Query: paged()},
	"POST " + projectGroup + "/releases":                                      {Tag: tVers, Summary: "Crear una versión", Perm: authz.ProjectLand, Body: relIn{}, Resp: releaseJSON{}, Status: 201, Desc: "Un borrador, o publicada de una vez si `publish` es `true`. Al publicarla se crea el marcador fijo de su etiqueta y sale el evento `release.published`. Con `trunk` sale del tronco de una versión (un `v1.0.1` desde `v1`): `tx` es un `@N` de ese tronco, y el marcador se crea allí."},
	"POST " + projectGroup + "/releases/generate-notes":                       {Tag: tVers, Summary: "Generar las notas de una versión", Perm: authz.ProjectLand, Body: relNotesIn{}, Resp: relNotesJSON{}, Desc: "Devuelve un borrador en markdown con lo que entró desde la versión publicada anterior (o desde `previous_tag`): propuestas unidas, issues cerrados, cambios sueltos y autores, agrupados por etiqueta según `release-note-settings`. No guarda nada. Solo nombra cosas de este proyecto que ve cualquiera que lo lea. `truncated` avisa de que no cupo todo. Con `trunk`, `tx` es de ese tronco y lo que solo existe allí se escribe como `v1@3`."},
	"GET " + projectGroup + "/next-release": {Tag: tVers, Summary: "Sugerir el número de la siguiente versión", Perm: authz.ProjectLand, Resp: relNextJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "El tronco del que saldría la versión (`principal` si falta)."}, {Name: "tx", In: "query", Type: "integer", Desc: "El `@N` de ese tronco hasta el que contar (sin él, la punta)."}},
		Desc:  "Solo propone: no crea nada. Cuenta desde la versión publicada anterior de la línea, sin lo revertido, y sube el número según las etiquetas y las secciones de las notas. `why` lo explica y `deciding` nombra los cambios que lo deciden. `tag` vacío: no hay número que proponer."},
	"GET " + projectGroup + "/releases/latest":   {Tag: tVers, Summary: "Última versión publicada", Public: true, Perm: authz.ProjectRead, Resp: releaseJSON{}, Desc: "La publicada no preliminar fijada con `latest`; si no hay ninguna, la de número de versión mayor (entre etiquetas sin número que comparar, la publicada más tarde)."},
	"GET " + projectGroup + "/releases/{tag}":    {Tag: tVers, Summary: "Una versión", Public: true, Perm: authz.ProjectRead, Resp: releaseJSON{}},
	"PATCH " + projectGroup + "/releases/{tag}":  {Tag: tVers, Summary: "Cambiar el título, las notas, si es preliminar o si es la última", Perm: authz.ProjectLand, Body: relPatchIn{}, Resp: releaseJSON{}, Desc: "En una versión publicada con un nombre protegido solo puede quien mantiene; con un token, además tiene que llevar `project.settings`. Con `text_version` (la del detalle), si el título o las notas ya son otros contesta 409 `text_changed` y no cambia nada."},
	"DELETE " + projectGroup + "/releases/{tag}": {Tag: tVers, Summary: "Borrar un borrador", Perm: authz.ProjectLand, NoContent: true, Desc: "Solo los borradores: una versión publicada no se borra."},
	"POST " + projectGroup + "/releases/{tag}/publish": {Tag: tVers, Summary: "Publicar un borrador", Perm: authz.ProjectLand, Resp: releaseJSON{},
		Query: []Param{{Name: "close_milestone", In: "query", Type: "boolean", Desc: "Con `true`, cierra además el hito que se llama como la etiqueta (`milestone_closed`); sus issues abiertas se quedan en él. Si no se cierra, la versión sale igual y `milestone_error` lo dice."},
			{Name: "imported", In: "query", Type: "boolean", Desc: "Con `true`, el borrador ya estaba publicado en otra instalación: se publica sin webhooks ni avisos y sin mover la marca de «la última» que haya. Pide además `project.settings`. Es lo que usa `jh org importar`."},
			{Name: "created_at", In: "query", Type: "string", Desc: "Con `imported`, cuándo se creó en el origen (RFC 3339, pasada)."},
			{Name: "published_at", In: "query", Type: "string", Desc: "Con `imported`, cuándo se publicó en el origen (RFC 3339, pasada)."},
			{Name: "latest", In: "query", Type: "boolean", Desc: "Con `imported`, era «la última»: se marca solo si aquí no hay otra marcada."},
			{Name: "withdrawn_reason", In: "query", Type: "string", Desc: "Con `imported`, estaba retirada y este era el motivo: queda retirada sin avisar."}}},
	"PUT " + projectGroup + "/releases/{tag}/schedule":    {Tag: tVers, Summary: "Publicar un borrador a una hora", Perm: authz.ProjectLand, Body: relScheduleIn{}, Resp: releaseJSON{}, Desc: "`publish_at` es una hora futura (RFC 3339), a un año como mucho; repetirlo la cambia. Con `close_milestone`, al publicarse cierra además el hito que se llama como la etiqueta. A esa hora se publica solo si quien lo pidió, con el mismo token, todavía puede publicar; si no, no sale, `publish_error` dice por qué y se le avisa. Con una aplicación conectada o una credencial de CI, 422."},
	"DELETE " + projectGroup + "/releases/{tag}/schedule": {Tag: tVers, Summary: "Cancelar la publicación programada", Perm: authz.ProjectLand, Resp: releaseJSON{}},
	"POST " + projectGroup + "/releases/{tag}/assets/{name}": {Tag: tVers, Summary: "Subir un adjunto a una versión", Perm: authz.ProjectLand, Upload: "application/octet-stream", Resp: assetJSON{}, Status: 201,
		Query: []Param{{Name: "replace", In: "query", Type: "boolean", Desc: "Con `true`, cambia el adjunto que ya tenga ese nombre. El viejo se sigue bajando hasta que el nuevo está entero."}},
		Desc:  "El cuerpo es el archivo, con `Content-Type: application/octet-stream`. `{name}` es el nombre con el que se baja. Hasta 256 MiB por archivo, 1 GiB y 100 archivos por versión. En una versión publicada con un nombre protegido solo puede quien mantiene; con un token, además tiene que llevar `project.settings`."},
	"DELETE " + projectGroup + "/releases/{tag}/assets/{name}": {Tag: tVers, Summary: "Borrar un adjunto de una versión", Perm: authz.ProjectLand, NoContent: true,
		Desc: "Solo lo subido por alguien: los `tar.gz` y `zip` que genera jighub no se borran. Las mismas reglas de nombres protegidos que al subir."},
	"GET " + projectGroup + "/markers":               {Tag: tVers, Summary: "Marcadores del tronco", Public: true, Perm: authz.ProjectRead, List: true, Resp: markerJSON{}, Query: paged(pTrunk), Desc: "Sin `trunk`, los de `principal`; con `trunk=nombre`, los de ese tronco."},
	"POST " + projectGroup + "/markers":              {Tag: tVers, Summary: "Crear un marcador", Perm: authz.ProjectLand, Body: markerIn{}, Resp: markerJSON{}, Status: 201, Query: []Param{pTrunk}, Desc: "`kind` es `fixed` (como una tag de git, no se mueve) o `moving`; `reason` es obligatorio y queda en la historia del proyecto para siempre. Con `trunk=nombre` se crea en ese tronco."},
	"POST " + projectGroup + "/markers/{name}/move":  {Tag: tVers, Summary: "Mover un marcador móvil", Perm: authz.ProjectLand, Body: markerIn{}, Resp: markerJSON{}, Query: []Param{pTrunk}, Desc: "`tx` y `reason` son obligatorios; `reason` queda en la historia del proyecto para siempre. Con `trunk=nombre`, el marcador de ese tronco."},
	"DELETE " + projectGroup + "/markers/{name}":     {Tag: tVers, Summary: "Borrar un marcador", Perm: authz.ProjectLand, NoContent: true, Desc: "Solo una persona: el marcador no vuelve y el nombre no se reutiliza, así que a un agente responde 403.", Query: []Param{{Name: "reason", In: "query", Type: "string", Required: true, Desc: "Por qué se borra. Queda en la historia del proyecto para siempre."}, pTrunk}},
	"GET " + projectGroup + "/release-note-settings": {Tag: tVers, Summary: "Cómo se agrupan las notas de versión", Public: true, Perm: authz.ProjectRead, Resp: relNoteSettingsJSON{}, Desc: "Las secciones por etiqueta, en orden, y las etiquetas que dejan un cambio fuera de las notas generadas. `default` avisa de que las secciones son las de omisión."},
	"PUT " + projectGroup + "/release-note-settings": {Tag: tVers, Summary: "Cambiar cómo se agrupan las notas de versión", Perm: authz.ProjectSettings, Body: relNoteSettingsIn{}, Resp: relNoteSettingsJSON{}, Desc: "Sustituye las dos listas (hasta 20 secciones, 20 etiquetas por sección y 20 de exclusión). Sin secciones se usan las de omisión. Un cambio entra en la primera sección que le toque; lo demás va a «Otros»."},
	"GET " + projectGroup + "/protected-markers":     {Tag: tVers, Summary: "Marcadores protegidos", Public: true, Perm: authz.ProjectRead, Resp: protectedMarkersJSON{}, Desc: "Los patrones de nombre que solo quien mantiene puede crear, mover o borrar, también al publicar una versión; de la ya publicada, solo quien mantiene cambia el título, las notas y los adjuntos."},
	"PUT " + projectGroup + "/protected-markers":     {Tag: tVers, Summary: "Cambiar los marcadores protegidos", Perm: authz.ProjectSettings, Body: protectedMarkersJSON{}, Resp: protectedMarkersJSON{}, Desc: "Sustituye la lista entera (hasta 20 patrones; `*` vale por cualquier tramo, por ejemplo `v*`). Una lista vacía quita la protección."},
	"GET " + projectGroup + "/trunks":                {Tag: tTroncs, Summary: "Troncos del proyecto", Public: true, Perm: authz.ProjectRead, Resp: trunkListJSON{}, Desc: "Lo que da jig de cada tronco (propósito, origen, punta, verde, incidente, quién lo creó, cierre) más cuántos cambios le faltan por injertar (`ahead`), los injertos que salieron y entraron, y el aviso de cierre por inactividad (`closes_at`). `open` y `max` son el cupo del proyecto (`[trunks] max` en jig.toml)."},
	"GET " + projectGroup + "/changes/{tx}/releases": {Tag: tVers, Summary: "Dónde está ya un cambio", Public: true, Perm: authz.ProjectRead, Resp: shippedJSON{}, Desc: "Desde qué versión publicada va incluido un `@N` de principal (`first`, y `stable` la primera que no es preliminar), qué troncos de versión lo tienen y, solo a miembros, en qué entornos está."},
	"GET " + projectGroup + "/trunks/{name}":         {Tag: tTroncs, Summary: "Un tronco por dentro", Public: true, Perm: authz.ProjectRead, Resp: trunkDetailJSON{}, Desc: "El tronco, los tramos que faltan por injertar (`pending`, hacia `pending_to`) y sus últimos 30 cambios, numerados en ese tronco (vacío en `principal`: su historia es `GET …/changes`). Un nombre con barra se escribe con `%2F`."},
	"POST " + projectGroup + "/trunks":               {Tag: tTroncs, Summary: "Crear un tronco", Perm: authz.ProjectTrunks, Body: trunkIn{}, Resp: trunkItemJSON{}, Status: 201, Desc: "Pide `project.land` y además `project.trunks`. `origin` es `tronco@N` o `@N` (vacío: la punta de `principal`). Con el máximo de troncos abiertos o el cupo por responsable alcanzados responde 429 `trunk_limit`; un nombre ya usado, 409. `purpose` queda en la historia del proyecto para siempre."},
	"POST " + projectGroup + "/trunks/{name}/close":  {Tag: tTroncs, Summary: "Cerrar un tronco", Perm: authz.ProjectTrunks, Body: trunkCloseIn{}, Resp: trunkItemJSON{}, Desc: "Pide `project.land` y además `project.trunks`. Un tronco cerrado queda de solo lectura y no se reabre. `grafted_to` anota dónde terminó el trabajo; `reason`, el motivo, que queda en la historia del proyecto para siempre. Un nombre con barra (`propuesta/3`) se escribe con `%2F`."},
	"GET " + projectGroup + "/swarm": {Tag: tVivo, Summary: "Enjambre", Public: true, Perm: authz.ProjectRead, Resp: swarmJSON{},
		Desc: "El enjambre de un vistazo. `stuck` es lo atascado (tronco en rojo, choques y rojos al entrar, cola parada, tropiezos del último día, carpetas paradas o sin latido, y los atascos que duran: `…/swarm/alerts`) y `needs_person`, lo que espera a una persona (preguntas, retenidos, despliegues y tareas por aprobar, topes y presupuestos de tokens agotados); `folders`, quién trabaja en qué, desde cuándo, sobre qué `@N` y qué archivos lleva sin entrar. Carpetas y listas son de los miembros: a quien no lo es le llegan vacías. `halted` dice que el enjambre está parado y `halt_reason`, solo a miembros, por qué. El aviso de un tope lo ve quien responde por el agente (y el agente). `forecast`, solo a miembros, es una estimación de a qué hora se vaciaría la cola de agentes (`queue`) y se agotaría cada presupuesto de tokens (`budgets`), al ritmo de las últimas 6 horas; con pocos datos no trae hora y `summary` dice por qué. Con `incomplete`, esas fuentes no se pudieron leer y puede faltar algo."},
	"GET " + projectGroup + "/verification": {Tag: tVivo, Summary: "Verificación", Public: true, Perm: authz.ProjectRead, Resp: verifyJSON{}, Query: []Param{pReadTrunk},
		Desc: "El `@verde`, el incidente abierto con sus sospechosos, la última corrida y las reversiones recientes, con la orden para recuperar cada una. `held` son las sospechas que el verificador no revierte solo (esperan a quien puede entrar cambios) y `untested`, por qué nadie está probando lo que entra."},
	"GET " + projectGroup + "/stats": {Tag: tVivo, Summary: "Estadísticas de los cambios", Public: true, Perm: authz.ProjectRead, Resp: statsJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "7, 30 (por defecto) o 90, contando hoy (días UTC)."},
			{Name: "trunk", In: "query", Type: "string", Desc: "Otro tronco; sin él, `principal`. De otro tronco solo cuenta lo que entró en él desde que nació, y no hay carpetas, verde ni choques."},
			{Name: "format", In: "query", Type: "string", Enum: []string{"csv"}, Desc: "`csv`: el mismo contenido como archivo CSV (con los lands por día), en lugar de JSON."}},
		Desc: "Cambios que entraron en el rango, cuántos quedaron en verde o se revirtieron, la mediana hasta el verde y los choques; en total, por agente, por persona y por carpeta, en orden alfabético (no es una clasificación). `green` y `pending` son `null` sin corridas en verde anotadas. `people` y `clashes` solo para miembros del proyecto. `truncated`: había más cambios de los que se cuentan (10 000). Puede llevar hasta un minuto de retraso."},
	"GET " + projectGroup + "/traffic": {Tag: tProys, Summary: "Tráfico del proyecto", Perm: authz.ProjectSettings, Resp: trafficJSON{},
		Desc: "Visitas a las páginas web del proyecto en los últimos 14 días (UTC): por día, las páginas más vistas y los dominios desde los que llegan. No cuenta la API, los robots ni los clones de jig. `visitors` es aproximado. Sin el permiso de ajustes responde 404, como un proyecto que no existe."},
	"GET " + projectGroup + "/verification/runs": {Tag: tVivo, Summary: "Corridas del verificador", Public: true, Perm: authz.ProjectRead, List: true, Resp: runJSON{}, Query: paged()},
	"GET " + projectGroup + "/approvals": {Tag: tVivo, Summary: "Aprobaciones de zona", Perm: authz.ProjectRead, List: true, Resp: approvalJSON{},
		Query: paged(Param{Name: "state", In: "query", Type: "string", Enum: []string{"pending", "approved", "landed", "rejected", "blocked"}, Desc: "Solo ese estado."},
			Param{Name: "trunk", In: "query", Type: "string", Desc: "Solo las de ese tronco (también uno cerrado; `principal` incluido)."}),
		Desc: "Los cambios retenidos por una zona de jig y en qué quedaron: los de principal y los de los demás troncos abiertos. jig numera las aprobaciones por tronco, así que fuera de principal cada una trae `trunk` y para decidirla se manda el mismo."},
	"POST " + projectGroup + "/approvals/{id}/approve": {Tag: tVivo, Summary: "Aprobar un cambio retenido", Perm: authz.ProjectApprove, Resp: decisionJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "Tronco de la aprobación, si no es principal."}},
		Desc:  "Solo una **persona** (un token de agente recibe 403) que no sea quien escribió el cambio ni responda en persona por el agente que lo escribió (`own_change`); de un agente de una organización deciden sus dueños y los mantenedores del proyecto. Única excepción: quien solo sugirió parte de la propuesta que espera, si no hay ninguna otra persona que pueda, y en la web con su sesión (con un token sigue siendo `own_change`, con el porqué en el mensaje). Repetirlo no cambia nada (`already: true`); si ya se rechazó, 409 `already_decided`. Queda quién decidió en jig y en la auditoría."},
	"POST " + projectGroup + "/approvals/{id}/reject": {Tag: tVivo, Summary: "Rechazar un cambio retenido", Perm: authz.ProjectApprove, Body: rejectIn{}, Resp: decisionJSON{},
		Query: []Param{{Name: "trunk", In: "query", Type: "string", Desc: "Tronco de la aprobación, si no es principal."}},
		Desc:  "Las mismas reglas que aprobar. `reason` es obligatorio y queda en la historia del proyecto para siempre; el agente recupera su cambio con `jig reclaim`."},
	"GET " + projectGroup + "/events": {Tag: tVivo, Summary: "Eventos del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: eventJSON{},
		Query: paged(Param{Name: "start", In: "query", Type: "string", Enum: []string{"now"}, Desc: "Sin `cursor`: `now` no devuelve nada y da el cursor de este momento, para recoger solo lo que pase después."}, pWait,
			Param{Name: "path", In: "query", Type: "string", Desc: "Solo lo que toca esas rutas (un archivo, una `carpeta/` o un patrón con `*`, `?` o `**`; se repite, hasta 10): acota los cambios de principal y los eventos de propuestas; lo demás sale igual. Con filtro, una página puede venir vacía y con cursor más adelante."}),
		Desc: "Los tipos de un webhook, para quien no puede recibirlos (un bot en la máquina de una persona) y sondea. Va del más viejo al más nuevo y `next_cursor` **siempre** viene (aunque la página esté vacía): guárdalo y vuelve a llamar con él. Los de issues, comentarios, propuestas, versiones, checks y verificador traen en `data` solo números e identificadores, sin títulos ni cuerpos: el texto se pide por su ruta. Los eventos no vencen; los de algo que ya no puedes leer no salen."},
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
	"POST " + projectGroup + "/webhooks/{id}/rotate-secret":        {Tag: tHooks, Summary: "Rotar el secreto", Perm: authz.ProjectSettings, Resp: webhookJSON{}, Desc: "Durante 24 horas las entregas van firmadas con el nuevo y con el anterior."},
	"POST " + projectGroup + "/webhooks/{id}/ping":                 {Tag: tHooks, Summary: "Enviar una prueba", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Status: 202},
	"GET " + projectGroup + "/webhooks/{id}/deliveries":            {Tag: tHooks, Summary: "Historial de entregas", Perm: authz.ProjectSettings, List: true, Resp: deliveryJSON{}, Query: paged(Param{Name: "state", In: "query", Type: "string", Enum: []string{"pending", "delivered", "failed"}, Desc: "Solo las de ese estado."}, Param{Name: "event", In: "query", Type: "string", Desc: "Solo las de ese tipo de evento (`GET /api/v1/webhook-event-types`, o `ping`)."}), Desc: "Las de los últimos 30 días, de la más nueva a la más vieja."},
	"GET " + projectGroup + "/webhooks/{id}/deliveries/{delivery}": {Tag: tHooks, Summary: "Una entrega", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Desc: "Con el cuerpo enviado, el extracto de la respuesta, cada intento y las cabeceras del último (`request_headers`, con la firma; `response_headers`, sin credenciales)."},
	"POST " + projectGroup + "/webhooks/{id}/deliveries/{delivery}/redeliver": {Tag: tHooks, Summary: "Reenviar una entrega", Perm: authz.ProjectSettings, Resp: deliveryJSON{}, Status: 202,
		Desc: "Crea una entrega nueva con el mismo evento (mismo `Jighub-Event-Id`), también si el webhook está pausado."},
	"POST " + projectGroup + "/webhooks/{id}/redeliver-failed": {Tag: tHooks, Summary: "Reenviar las entregas fallidas", Perm: authz.ProjectSettings, Body: redeliverFailedIn{}, Resp: redeliverFailedJSON{}, Status: 202,
		Desc: redeliverFailedDesc},
	"GET " + projectGroup + "/automations": {Tag: tAutos, Summary: "Reglas del proyecto", Perm: authz.ProjectSettings, List: true, Resp: automationJSON{}, Query: paged()},
	"POST " + projectGroup + "/automations": {Tag: tAutos, Summary: "Crear una regla", Perm: authz.ProjectSettings, Body: automationIn{}, Resp: automationJSON{}, Status: 201,
		Desc: "Parejas admitidas: `opened`, `labeled` o `fixed` con `assign` o `label`; `labeled`, además `queue`; `opened` o `labeled`, además `due`; `closed` con `assign` o `label`; `stale` con `notify` o `unassign`. Además de `project.settings`, piden `project.read`; `assign`, `project.land`. La regla actúa a nombre de quien la crea; creada con un token, queda limitada a lo que ese token alcanza y se apaga si el token se revoca o vence. Hasta 20 por proyecto; 30 acciones por hora y regla y 100 por proyecto."},
	"GET " + projectGroup + "/automations/preview": {Tag: tAutos, Summary: "A qué afectaría una regla", Perm: authz.ProjectSettings, Resp: automationPreviewJSON{},
		Desc: "No guarda nada. Pide los mismos permisos que crear la regla. `labeled` enseña los abiertos que hoy llevan la etiqueta y `closed` los cerrados en los últimos 30 días: al crear la regla, esas dos solo cuentan lo que pase después.",
		Query: []Param{
			{Name: "trigger", In: "query", Type: "string", Required: true, Enum: []string{"labeled", "closed", "stale"}},
			{Name: "action", In: "query", Type: "string", Required: true, Enum: []string{"assign", "notify"}},
			{Name: "label", In: "query", Type: "string", Desc: "Con `labeled`."},
			{Name: "days", In: "query", Type: "integer", Desc: "Con `stale`: de 1 a 365."},
			{Name: "assignee", In: "query", Type: "string", Desc: "Con `assign`."},
		}},
	"GET " + projectGroup + "/automations/runs": {Tag: tAutos, Summary: "Lo que hicieron las reglas", Perm: authz.ProjectSettings, List: true, Resp: automationRunJSON{}, Query: paged(), Desc: "Las 200 más recientes. El registro dura 90 días."},
	"PATCH " + projectGroup + "/automations/{id}": {Tag: tAutos, Summary: "Pausar o encender una regla", Perm: authz.ProjectSettings, Body: automationPatchIn{}, Resp: automationJSON{},
		Desc: "Encenderla la deja a tu nombre, pide los mismos permisos que crearla (con `assign`, también `project.land`) y, con un token, la limita a ese token. Vuelve a contar desde ahora. Si ya estaba encendida no cambia nada."},
	"DELETE " + projectGroup + "/automations/{id}": {Tag: tAutos, Summary: "Borrar una regla", Perm: authz.ProjectSettings, NoContent: true, Desc: "Lo que la regla hizo se queda en el registro."},
	"GET " + projectGroup + "/recurring-issues": {Tag: tAutos, Summary: "Issues que se repiten y trabajo programado", Perm: authz.ProjectComment, List: true, Resp: recurringJSON{}, Query: paged(),
		Desc: "Con `project.settings`, o siendo del proyecto con `project.comment`. `waiting` dice por qué una encendida no crea ahora."},
	"POST " + projectGroup + "/recurring-issues": {Tag: tAutos, Summary: "Crear un issue que se repite", Perm: authz.ProjectSettings, Body: recurringIn{}, Resp: recurringJSON{}, Status: 201,
		Desc: "Cada día (`every: day`), cada semana (`every: week`, `weekdays` con uno o varios días, 0 domingo a 6 sábado; con `every_weeks: 2`, cada dos semanas) o cada mes (`every: month`, `day` 1 a 31; en un mes más corto, el último día), a la `hour` en UTC. El texto va en `body` o sale de la plantilla `template`. Además de `project.settings` pide `project.comment`, y con `labels`, `assignees` o `type`, `project.land`. El issue lo abre quien crea la repetición; creada con un token, queda limitada a él. Hasta 20 por proyecto.\n\nTrabajo para el enjambre: con `queue` el issue entra en la cola de agentes (con `priority`, `needs`, `folders`, `size` y `level`), y con `plan` se crea un plan entero (como `POST …/issues/plan`; `title` y `body` son los del padre, y no van `template`, `assignees` ni `type`). Cualquiera de los dos lo crea, pausa, ajusta y borra solo una persona con `project.land`, y en cada fecha quien lo puso tiene que seguir pudiendo: si no, se apaga. Con el proyecto archivado, sin enlace, parado, congelado o con la cola llena no crea y lo dice en `waiting`; al levantarse crea uno. Con `skip_if_open` en false, `max_open` dice cuántas abiertas se toleran."},
	"PATCH " + projectGroup + "/recurring-issues/{id}": {Tag: tAutos, Summary: "Pausar, encender o cambiar una repetición", Perm: authz.ProjectSettings, Body: recurringPatchIn{}, Resp: recurringJSON{},
		Desc: "Encenderla la deja a tu nombre y la próxima fecha es la siguiente desde ahora: no recupera las saltadas. Con campos de la definición (los de crearla) la cambia sin borrarla: solo toca lo que venga, pide lo mismo que crearla como queda, la deja a tu nombre y la próxima fecha solo se mueve si cambia el horario. Con `queue` o `plan`, solo una persona con `project.land`."},
	"DELETE " + projectGroup + "/recurring-issues/{id}": {Tag: tAutos, Summary: "Borrar una repetición", Perm: authz.ProjectSettings, NoContent: true, Desc: "Los issues que creó se quedan. Con `queue` o `plan`, solo una persona con `project.land`."},
	"POST " + projectGroup + "/recurring-issues/{id}/launch": {Tag: tAutos, Summary: "Lanzar ahora una repetición", Perm: authz.ProjectLand, Resp: recurringLaunchJSON{}, Status: 201,
		Desc: "Solo una persona: crea ya el issue o el plan a su nombre, sin mover el horario. Pide lo que pediría crear esa repetición (sin `queue` ni `plan`, además `project.settings`). 409 `conflict` si ya hay abiertas las que se toleran o el proyecto no admite trabajo ahora."},
	"GET /api/v1/openapi.json": {Tag: tRef, Summary: "Esta especificación", Public: true, Desc: "OpenAPI 3.1 en JSON."},
}

var pathParamDocs = map[string]string{
	"org": "Identificador de la organización.", "project": "Identificador del proyecto dentro de la organización.",
	"tx": "Número de cambio (`12` o `@12`).", "number": "Número del issue o de la propuesta.", "id": "Identificador.",
	"label": "Nombre de la etiqueta.", "name": "Nombre del marcador, del check o del paquete (sin la organización); el del check va escapado en la ruta (`ci/build` es `ci%2Fbuild`).", "delivery": "Identificador de la entrega.",
	"format": "Formato del paquete: `npm` o `generic`.", "version": "Número de versión del paquete.",
	"handle": "Nombre de usuario.", "client": "Identificador de cliente de la aplicación.",
	"archive":  "Qué se pide: `@85.tar.gz`, `punta.zip` o `<marcador>.tar.gz`; con `.sha256` detrás, su suma.",
	"relation": "`blocked_by` o `blocks`.", "target": "Identificador del proyecto del otro issue, en la misma organización.", "other": "Número del otro issue.",
}

var pathParamRE = regexp.MustCompile(`\{([a-z]+)\}`)

// ---- reflexión ----

type builder struct {
	comps   map[string]*Schema
	types   map[string]reflect.Type // qué tipo Go dio cada componente
	clashes []string
}

func newBuilder() *builder {
	return &builder{comps: map[string]*Schema{}, types: map[string]reflect.Type{}}
}

// jsonShape son los campos con que un tipo sale en JSON, para saber si dos con el mismo nombre dicen lo mismo.
func jsonShape(t reflect.Type) string {
	var out []string
	for _, f := range reflect.VisibleFields(t) {
		if tag := f.Tag.Get("json"); f.IsExported() && !f.Anonymous && tag != "-" {
			name, _, _ := strings.Cut(tag, ",")
			out = append(out, name+" "+f.Name+" "+f.Type.Kind().String())
		}
	}
	sort.Strings(out)
	return strings.Join(out, ";")
}

var timeType = reflect.TypeOf(time.Time{})
var rawType = reflect.TypeOf(json.RawMessage{})
var uuidType = reflect.TypeOf(uuid.UUID{})

// compNames pone nombre propio al tipo de otro paquete cuyo nombre ya usa un esquema distinto: sin él los dos compartirían
// componente y la especificación (y los SDK) describirían a uno con los campos del otro.
var compNames = map[reflect.Type]string{
	reflect.TypeOf(contexto.Change{}):              "ContextChange",
	reflect.TypeOf(jigd.Change{}):                  "ChangedFile",
	reflect.TypeOf(jigd.Check{}):                   "ServerCheck",
	reflect.TypeOf(jigd.Link{}):                    "JigLink",
	reflect.TypeOf(releases.Contributor{}):         "ReleaseContributor",
	reflect.TypeOf(releases.Summary{}):             "ReleaseSummary",
	reflect.TypeOf(conv.FollowedTopic{}):           "FollowedDiscussionTopic",
	reflect.TypeOf(trunks.LineChange{}):            "DivergentChange",
	reflect.TypeOf(tokens.OrgAccess{}):             "OrgAccessToken",
	reflect.TypeOf(celdas.Line{}):                  "CellLine",
	reflect.TypeOf(copiarorg.Change{}):             "ConfigChange",
	reflect.TypeOf(accounts.ContributionCounts{}):  "OrgContributionCounts",
	reflect.TypeOf(accounts.ContributionProject{}): "OrgContributionProject",
	reflect.TypeOf(antesdesubir.Migration{}):       "SchemaMigration",
}

func compName(t reflect.Type) string {
	if n, ok := compNames[t]; ok {
		return n
	}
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
	case t == uuidType: // en JSON es un texto, no los 16 bytes del tipo
		return &Schema{Kind: "string"}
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
		if prev, seen := b.types[name]; seen && prev != t && jsonShape(prev) != jsonShape(t) {
			b.clashes = append(b.clashes, name+": "+prev.String()+" y "+t.String())
		}
		if _, seen := b.comps[name]; !seen && name != "" {
			obj := &Schema{Kind: "object", Name: name}
			b.comps[name], b.types[name] = obj, t // antes de recorrer, por si el tipo se refiere a sí mismo
			obj.Fields = b.fields(t)
			if other, ok := alsoFields[t]; ok {
				obj.Fields = addOptional(obj.Fields, b.fields(other))
			}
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

// addOptional añade a fields, como opcionales, los de more que aún no estén.
func addOptional(fields, more []Field) []Field {
	for _, f := range more {
		if !slices.ContainsFunc(fields, func(x Field) bool { return x.Name == f.Name }) {
			f.Required = false
			fields = append(fields, f)
		}
	}
	return fields
}

// page arma el esquema de una lista de elem. whole, si no es nil, es la página entera: dice qué campos lleva además de data y
// next_cursor, y si estos dos van siempre.
func (b *builder) page(elem reflect.Type, whole any) *Schema {
	s := &Schema{Kind: "object", Page: true, Name: titleName(elem.Name()) + "Page", Fields: []Field{
		{Name: "data", Required: true, Schema: &Schema{Kind: "array", Elem: b.schema(elem)}},
		{Name: "next_cursor", Required: true, Schema: &Schema{Kind: "string", Nullable: true}},
	}}
	if whole != nil {
		for _, f := range b.fields(reflect.TypeOf(whole)) {
			switch f.Name {
			case "data":
				s.Fields[0].Required = f.Required
			case "next_cursor":
				s.Fields[1].Required = f.Required
			default:
				s.Fields = append(s.Fields, f)
			}
		}
	}
	return s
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
	b := newBuilder()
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
		op := Op{Method: method, Path: path, Tag: d.Tag, Summary: d.Summary, Desc: d.Desc, Perm: d.Perm, Public: d.Public, Status: d.Status, NoContent: d.NoContent, Immutable: d.Immutable, Documented: documented, Upload: d.Upload, Download: d.Download, repeat: repeatable[pat]}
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
				op.Resp = b.page(rt, d.Page)
				if prev := b.comps[op.Resp.Name]; prev == nil || len(prev.Fields) <= len(op.Resp.Fields) {
					b.comps[op.Resp.Name] = op.Resp
				}
			} else {
				op.Resp = b.schema(rt)
			}
		}
		if d.Accepted != nil {
			op.Accepted = b.schema(reflect.TypeOf(d.Accepted))
		}
		gi, ok := idx[op.Tag]
		if !ok {
			gi = idx[tRef]
		}
		sp.Groups[gi].Ops = append(sp.Groups[gi].Ops, op)
	}
	b.schema(reflect.TypeOf(ErrorBody{}))
	sp.Clashes = b.clashes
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
	readable := map[string]bool{} // las rutas con GET: las que admiten If-Match
	for _, g := range sp.Groups {
		for _, op := range g.Ops {
			if op.Method == "GET" {
				readable[op.Path] = true
			}
		}
	}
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
			if op.Accepted != nil {
				resps["202"] = map[string]any{"description": "Aceptado: queda pendiente.", "content": map[string]any{"application/json": map[string]any{"schema": op.Accepted.json(false)}}}
			}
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
			for code, d := range commonFailures(op) {
				resps[code] = map[string]any{"description": d, "content": errRef}
			}
			repeatResponses(op.repeat, ok, resps, errRef)
			gatewayHeaders(oa, resps, op, readable[op.Path], errRef)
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
			"description": "API REST de jighub: proyectos de jig, su tronco lineal, el código con su autoría, issues, propuestas, verificación y webhooks.\n\nToken: `Authorization: Bearer jh_pat_…` (o `jh_agt_…` de un agente). Listas por cursor `{data, next_cursor}`; errores `{error: {code, message, request_id}}`; límites por token en `X-RateLimit-*`. Cuando a un token personal o de agente le quedan menos de 7 días, las respuestas traen `Jighub-Token-Expires` con la fecha (RFC 3339); los de aplicaciones (OAuth), que se renuevan solos, no."},
		"servers":    []any{map[string]any{"url": sp.BaseURL}},
		"tags":       tags,
		"paths":      paths,
		"components": map[string]any{"schemas": schemas, "securitySchemes": map[string]any{"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "description": "Token largo de una persona (`jh_pat_…`) o de un agente (`jh_agt_…`). Nunca en la dirección."}}},
	}
}

// commonFailures son los demás códigos que puede contestar una operación según lo que hace; `error.code` dice cuál es.
func commonFailures(op Op) map[string]string {
	out := map[string]string{
		"500": "Falla del servidor; da el `X-Request-Id`.",
		"502": "jig no contestó como se esperaba (`upstream_error`; con `unknown_outcome`, mira si se hizo antes de repetir).",
		"503": "No disponible ahora (`server_busy`, `unavailable`, `disk_full`…); si trae `Retry-After`, repite pasado ese tiempo.",
	}
	if op.Method != http.MethodGet {
		out["402"] = "Se pasó un cupo del plan (`quota_exceeded`)."
		out["409"] = "El estado actual no lo permite (`conflict` u otro código)."
	}
	if op.Body != nil || op.Upload != "" {
		out["413"] = "El cuerpo es demasiado grande."
		out["415"] = "El cuerpo no va en el tipo que la ruta admite (`unsupported_media_type`)."
	}
	return out
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// serveSpec contesta /api/v1/openapi.json.
func (a *API) serveSpec(w http.ResponseWriter, r *http.Request, c caller) {
	ok(w, a.Build().OpenAPI(a.d.Version))
}
