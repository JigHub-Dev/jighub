package vbase

import (
	"github.com/a-h/templ"
	"jighub/internal/checks"
	"jighub/internal/conv"
	"jighub/internal/deployments"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/participantes"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Page reúne lo que todas las páginas de la aplicación comparten para armar el shell.
type Page struct {
	Title  string
	User   *store.User
	Proj   *ProjectRef
	Status *Status
	Active string // código, tronco, ...
	Crumbs []Crumb
	// Flash es un aviso de una sola vez tras un formulario.
	Flash     string
	FlashKind string
	// CanSettings muestra «Ajustes» en la navegación del proyecto (mantenedores y dueños).
	CanSettings bool
	// Visitante pone la cabecera mínima del inicio sin cuenta.
	Visitante bool
	// SesionSinLeer: la página sale sin haber leído la sesión (rechazo temprano, base caída): no ofrece «Entrar».
	SesionSinLeer bool
	// Tronco es el aviso de que se mira un tronco distinto de principal; nil en principal (code_troncos.go).
	Tronco *TroncoVM
	// MotiveRefs son las referencias automáticas con que se pintan los motivos de sus listas (referencias.go).
	MotiveRefs []md.Autolink
	// NoFreezeBanner: la página ya enseña las ventanas de congelación (congelacion.go).
	NoFreezeBanner bool
	// Meta son los metadatos de buscador y tarjeta social; nil = noindex (seo.go). shellProps los descarta si hay sesión o el proyecto no es público.
	Meta *ui.Meta
}

// ProjectArchived: la página es de un proyecto archivado, que es de solo lectura: no ofrece nada que escriba.
func (p Page) ProjectArchived() bool { return p.Proj != nil && p.Proj.Project.ArchivedAt.Valid }

// Crumb es una miga de pan.
type Crumb struct {
	Label string
	Href  string
}

// AuthPage es el dato de las pantallas de entrada y registro.
type AuthPage struct {
	Title  string
	Origin string
	// Providers son los botones «Entrar con …» de los proveedores configurados; Notice es un aviso de una entrada anterior.
	Providers  []ProviderLink
	Notice     string
	NoticeKind string
	// Signup es la política de altas (JIGHUB_SIGNUP): qué se le dice a quien no tiene cuenta.
	Signup string
	// SSO muestra el botón «Entrar con inicio de sesión único»: hay alguna conexión activa en esta instalación (sso.go).
	SSO bool
	// Terms es la versión de las condiciones que acepta quien cree una cuenta desde esta pantalla (legal.go); vacía si no se piden.
	// Abuse: hay un contacto de abuso que enseñar.
	Terms string
	Abuse bool
	// Codigo es el de la primera cuenta que venía en la dirección, para no tener que escribirlo.
	Codigo string
	// NoPasskeys: la dirección es una IP y ahí no hay passkeys (auth/sin_dominio.go).
	NoPasskeys bool
	// Gated: se acaba de llegar aquí desde una página que pide cuenta (un enlace recibido), y hay que decirlo.
	Gated bool
}

// TrunkVM es el dato de la pestaña Tronco.
type TrunkVM struct {
	Page
	TrunkPage
	// RevertManyHref lleva a revertir varios cambios; vacío para quien no puede.
	RevertManyHref string
	// News es lo que entró desde la última visita (tronco_visita.go); nil: nada que decir.
	News *TrunkNewsVM
}

// DeclaredOrigin es lo que el jig de origen dice de un cambio subido, ya en texto y recortado; nada lo comprobó este servidor.
type DeclaredOrigin struct {
	Project  string
	Sections []DeclaredSection
}

// DeclaredSection es uno de los datos declarados, línea a línea.
type DeclaredSection struct {
	Title string
	Lines []string
}

// ChangeVM es el dato de la página de un cambio.
type ChangeVM struct {
	Page
	Change
	Tab  string // resumen | archivos | revision
	Base string
	// Origin es lo declarado por el jig de origen (origen_declarado.go); nil si el cambio no se subió con jig.
	Origin *DeclaredOrigin
	X      ChangeConv     // lo de jighub: conversación, etiquetas y revisión
	Cov    *jigd.Coverage // pestaña Pruebas: cómo lo cubrió el verificador (P4.5)
	// Missing es lo que suele entrar con estos archivos y no entró (code_history.go); solo principal y con sesión.
	Missing []MissingVM
	// Debiles son las pruebas que este cambio debilita (debiles.go) y PruebasNuevas, las que añade.
	Debiles       []Debil
	PruebasNuevas int
	// Listed es la parte de Files que pinta el resumen (touchedListed como mucho); la lista entera está en la pestaña Archivos.
	Listed []jigd.Change
	// Autoria es de qué cuentas es el cambio (autoria.go).
	Autoria AutoriaCambio
	// RequestHref lleva al pedido del que es este cambio (pedido.go); vacío si no es de ninguno que quien mira pueda ver.
	RequestHref string
	// Gasto son los tokens que alguien anotó para este @N, con quién los envió (gasto.go). Vacío para quien no es miembro.
	Gasto []store.TokenUsageOfChangeRow
	// SinCheck es por qué entró sin comprobación previa (sin_check.go); vacío si no consta.
	SinCheck string
	// Batch es el lote de la cola de land en que entró, solo para miembros y mientras siga entre los 50 recientes de jigd.
	Batch *BatchRef
	// Checks son los estados que una CI externa reportó sobre el cambio (internal/checks).
	Checks []checks.Check
	// ChecksUnread: no se pudieron leer; una lista vacía no dice que no haya ninguna.
	ChecksUnread bool
	// Analysis es lo que dicen los informes enviados sobre este @N (analisis_page.go); nil si no hay o no se pueden ver.
	Analysis *ChangeAnalysis
	// Tests son las pruebas enviadas sobre este @N (resultados_pruebas.go); nil si no hay o no se pueden ver.
	Tests *TestsVM
	// Prueba es el bloque de arriba del resumen (prueba_del_cambio.go); nil si no hay nada que enseñar.
	Prueba templ.Component
	// RunLog es el final del registro de la corrida que falló, si el cambio está en rojo o revertido; nil para quien no es miembro.
	RunLog *jigd.RunLog
	// RunFailures son las pruebas que fallaron en esa corrida; se enseñan con RunLog.
	RunFailures []jigd.TestFailure
	// DiffAnalysis es de dónde saca la pestaña «Archivos» las líneas marcadas (analisis_diff.go); vacío: no hay.
	DiffAnalysis string
	// DiffMine es de dónde saca esa pestaña qué archivos son de quien mira (mios.go); vacío sin sesión.
	DiffMine string
	// RevertHref es la página para revertir el cambio; vacío para quien no puede.
	RevertHref string
	// FormatHref es la página para apuntarlo como cambio de solo formato; vacío para quien no puede.
	FormatHref string
	// ProposeHref lleva a proponer al original un cambio propio de un derivado, y ProposeTo dice cuál es; vacíos si no toca.
	ProposeHref, ProposeTo string
	// CarryHref es la página para llevarlo a una versión (llevar.go); vacío para quien no puede o si no hay a dónde.
	CarryHref string
	// UndoHref y BringHref son, en la pestaña de archivos, de dónde salen «Deshacer» y «Traer» de la isla del diff (code_parche.go).
	UndoHref, BringHref string
	// Envs son los entornos que tienen este cambio, solo para miembros (despliegues.go).
	Envs []deployments.Presence
	// Releases dice en qué versión publicada salió (versiones_incluido.go); nil si no hay nada que decir.
	Releases *ChangeReleases
	// CITokenHref lleva a crear el token de máquina de la CI, ya rellenado; vacío si la persona no puede reportar estados.
	CITokenHref string
	// NextUnreviewed es el cambio anterior que sigue sin revisar, para quien puede revisar; 0 si no hay.
	NextUnreviewed uint64
	// Extra son las acciones propias de la página para un comentario (voto y respuesta en una discusión); van en su fila.
	Extra func(conv.Comment) templ.Component
	// TitlesHref: en una propuesta, a dónde se eliminan los títulos anteriores (vacío: no puede, o no hay).
	TitlesHref string
	// AgentSummary es la tarjeta del resumen hecho por un agente (resumenes.go); nil: no hay.
	AgentSummary *SummaryVM
	// Unseen es el aviso de comentarios nuevos desde la última visita (visitas.go).
	Unseen *UnseenVM
	// Pinned es el comentario fijado y CanPin, si quien mira puede fijar (fijados.go).
	Pinned *PinVM
	CanPin bool
	// Participants es quién está en la conversación (participantes.go).
	Participants []participantes.Participant
	// Reminder es «Recordármelo» de quien mira (recordatorios.go).
	Reminder *ReminderVM
}

func (vm ChangeVM) ExtraV(c conv.Comment) templ.Component {
	if vm.Extra == nil {
		return nil
	}
	return vm.Extra(c)
}
