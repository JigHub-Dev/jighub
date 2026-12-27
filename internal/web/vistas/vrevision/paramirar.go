package vrevision

import (
	"github.com/a-h/templ"
	"github.com/google/uuid"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// InboxItem es una fila de «Avisos».
type InboxItem struct {
	Key      string // a<id> (aviso) o m<uuid> (mención de la conversación)
	Kind     string
	Label    string
	Icon     string
	Title    string
	Body     string
	Href     string
	Project  string // organización/proyecto (ui.FullName); vacío si el aviso no es de un proyecto
	ProjHref string
	At       time.Time
	New      bool
	Done     bool
	Tx       uint64
	Detail   map[string]any
	Digest   bool
	Count    int
	Group    string    // tipo para los filtros (inboxTypes)
	Saved    bool      // guardado: no se cierra con «Marcar todo como hecho»
	Snoozed  bool      // pospuesto y todavía no es la hora
	Until    time.Time // cuándo vuelve, si está pospuesto
	Thread   bool      // es de una conversación que se puede silenciar
	Informa  bool      // solo cuenta algo (notify.Informational): va detrás de lo que pide a la persona
	More     int       // cuántos avisos más como este quedan plegados en su fila (paramirar_muchos.go)
	MoreHref string    // dónde verlos todos
	ProjectV uuid.UUID `json:"-"` // el del aviso, para los títulos de sus motivos
}

// InboxVM es el dato de la bandeja.
type InboxVM struct {
	vbase.Page
	// Shown es cuántas filas de Items se pintan; el resto llega al bajar o con «Ver más». 0: todas.
	Shown    int
	Items    []InboxItem
	Snoozed  []InboxItem // «Pospuestos»: salen de la lista y del contador hasta su hora
	Digests  []InboxItem
	Selected *InboxItem
	Preview  *InboxPreview
	// TitleRich es el título del elegido con sus referencias automáticas: en la lista la fila entera es un enlace.
	TitleRich templ.Component
	NewCount  int
	Fragment  bool
	Tipo      string // filtro por tipo (?tipo=)
	Proyecto  string // filtro por proyecto (?proyecto=organización/proyecto)
	NParam    string // lo que la URL guarda de la selección: la clave del aviso, o «-» si no hay ninguno elegido
	Tabs      []InboxTab
	TabNow    string         // nombre del tipo elegido, para el menú de pantallas estrechas
	Projects  []InboxProject // vacío si todo viene de un solo proyecto
	Presets   []SnoozePreset
	Empty     bool   // no hay nada en ningún filtro: ni pendientes ni pospuestos
	PrevPage  string // páginas de «Guardados» (paramirar_guardados.go); vacíos si no hay
	NextPage  string
}

// InboxTab es una pestaña de la lista: un tipo de aviso con su contador.
type InboxTab struct {
	Label   string
	Count   int
	Href    string
	Current bool
}

// InboxProject es una entrada del menú de proyectos de la lista.
type InboxProject struct {
	Name    string
	Count   int
	Href    string
	Current bool
}

// SnoozePreset es una opción de «Posponer» con la hora a la que vuelve el aviso.
type SnoozePreset struct {
	Key   string // 1h | manana | semana
	Label string
	At    time.Time
	Hint  string
}

// inboxTypes son los tipos que filtran la lista, en el orden de las pestañas (los mismos de la API).
var InboxTypes = conv.NoticeTypes

const InboxSaved = "guardados"

func ValidInboxTipo(t string) bool {
	if t == InboxSaved {
		return true
	}
	for _, x := range InboxTypes {
		if x.Key == t {
			return true
		}
	}
	return false
}

// inboxQuery arma la URL de la bandeja con sus filtros y la selección.
// InboxStep es cuántas filas se pintan de entrada, y cuántas más cada vez que se llega al final.
const InboxStep = 25

// Painted son las filas de la lista que se pintan.
func (vm InboxVM) Painted() []InboxItem {
	if vm.Shown <= 0 || vm.Shown >= len(vm.Items) {
		return vm.Items
	}
	return vm.Items[:vm.Shown]
}

// more es la dirección de la lista con ver filas, con los filtros y el elegido de ahora.
func (vm InboxVM) more(base string, ver int) string {
	v := strings.TrimPrefix(InboxQuery(vm.Tipo, vm.Proyecto, vm.NParam), "/avisos")
	sep := "?"
	if v != "" {
		sep = "&"
	}
	return base + v + sep + "ver=" + strconv.Itoa(ver)
}

func InboxQuery(tipo, proyecto, n string) string {
	v := url.Values{}
	if tipo != "" {
		v.Set("tipo", tipo)
	}
	if proyecto != "" {
		v.Set("proyecto", proyecto)
	}
	if n != "" {
		v.Set("n", n)
	}
	if len(v) == 0 {
		return "/avisos"
	}
	return "/avisos?" + v.Encode()
}

// InboxPreview es la vista previa de la derecha: el motivo y los archivos del cambio al que se refiere el aviso.
type InboxPreview struct {
	Agent  string
	Motive string
	// MotiveRich, si no es nil, pinta el motivo en lugar de Motive (con sus referencias automáticas).
	MotiveRich templ.Component
	Task       string
	Files      []jigd.FileDiff
	Added      int
	Remove     int
	Hidden     int
	// SinPruebas dice que no hay ningún runner que vaya a probarlo; PuedeConectar, si quien mira puede poner uno.
	SinPruebas    string
	PuedeConectar bool
}

func KindLabel(k string) (string, string) {
	switch k {
	case "aprobacion":
		return "Aprobación pendiente", "shield-check"
	case "despliegue":
		return "Despliegue", "globe"
	case onboarding.KindImportRetired:
		return "Importación cancelada", "folders"
	case "historia":
		return "Historia de git subida", "activity"
	case "decision":
		return "Decisión sobre lo tuyo", "gavel"
	case "incidente":
		return "Incidente sin dueño", "triangle-alert"
	case "reversion":
		return "Reversión de lo tuyo", "undo-2"
	case "reparo":
		return "Reparos de revisión", "message-square"
	case "reparacion":
		return "Reparación pendiente", "undo-2"
	case "espacio":
		return "Espacio casi lleno", "folders"
	case "clave":
		return "Clave filtrada", "key-round"
	case "caducidad":
		return "Credencial que caduca", "key-round"
	case "repeticion":
		return "Issue que se repite, apagado", "circle-pause"
	case "regla":
		return "Automatización apagada", "circle-pause"
	case "cola-agentes":
		return "Cola de agentes", "enjambre"
	case "apartada":
		return "Tarea apartada", "circle-dot"
	case "wiki-sugerencia":
		return "Sugerencia a la wiki", "git-compare"
	case "ofrecimiento":
		return "Ofrecimiento de ayuda", "users"
	case "reconocimiento":
		return "Ayuda reconocida", "users"
	case "primera-contribucion":
		return "Textos en espera", "clock"
	case "afecta-fuera":
		return "Propuesta que afecta a lo tuyo", "git-compare"
	case "filtro":
		return "Nuevo en un filtro", "funnel"
	case "vence":
		return "Issue por vencer", "circle-dot"
	case "pregunta":
		return "Pregunta de un agente", "message-square"
	case "enjambre-atascado":
		return "El enjambre se atasca", "triangle-alert"
	case "recordatorio":
		return "Recordatorio", "clock"
	case "agente-atascado":
		return "Agente atascado", "circle-pause"
	case "tope-agente": // el mismo tipo avisa de un tope, de una parada hecha por una persona y de una pausa
		return "Parada de agentes", "circle-pause"
	case "presupuesto":
		return "Presupuesto de tokens", "chart-column"
	case "version-nueva":
		return "Versión nueva", "tag"
	case "marcador-movido":
		return "Marcador movido", "bookmark"
	case "ruta-cambiada":
		return "Cambió un archivo que sigues", "eye"
	case "busqueda-nueva":
		return "Nuevo en una búsqueda guardada", "search"
	case "reporte-seguridad":
		return "Reporte de seguridad", "shield-check"
	case "webhook-pausado":
		return "Webhook en pausa", "circle-pause"
	case "espejo-fallido":
		return "Falló el espejo saliente", "triangle-alert"
	case "mencion", "mention":
		return "Mención", "message-square"
	case conv.NoticePurgeRequest:
		return "Piden eliminar algo tuyo", "trash-2"
	case conv.NoticePurgeConfirm:
		return "Eliminación por confirmar", "trash-2"
	case "reply":
		return "Respuesta", "message-square"
	case conv.NoticeAnswerAccepted:
		return "Aceptaron tu respuesta", "circle-check"
	case conv.NoticeAnnouncement:
		return "Anuncio en un proyecto que observas", "message-square"
	case conv.NoticeWelcome:
		return "Saludo de un proyecto", "message-square"
	case "ref":
		return "Referencia", "link"
	case conv.NoticeDiscussionFollow:
		return "Comentario en una discusión que sigues", "message-square"
	case "review", "review_ok":
		return "Revisión", "eye"
	case "review_request":
		return "Te pidieron revisar", "eye"
	case conv.NoticeFollowComment:
		return "Comentario en algo que sigues", "message-square"
	case conv.NoticeFollowVersion:
		return "Versión nueva de algo que sigues", "git-compare"
	case conv.NoticeFollowMerged:
		return "Unida una propuesta que sigues", "git-merge"
	case conv.NoticeFollowClosed:
		return "Cerrada una propuesta que sigues", "circle-check"
	case conv.NoticeFollowApproved:
		return "Visto bueno en algo que sigues", "circle-check"
	case conv.NoticeFollowChanges:
		return "Piden cambios en algo que sigues", "eye"
	case "assigned":
		return "Te asignaron un issue", "circle-dot"
	case "stale":
		return "Sin actividad", "circle-dot"
	case "closed":
		return "Issue cerrado", "circle-check"
	case "reopened":
		return "Issue reabierto", "refresh-cw"
	case "unblocked":
		return "Issue desbloqueado", "circle-check"
	case "subs_done":
		return "Sub-issues cerrados", "circle-check"
	case "sub_replaced":
		return "Un sub-issue cambió de padre", "list-tree"
	case "dep_removed":
		return "Se quitó un bloqueo", "list-tree"
	case "issue-abierto":
		return "Issues nuevas", "circle-dot"
	case "resumen-tarea":
		return "Resumen de una tarea", "enjambre"
	case "digest-seguidos":
		return "Resumen semanal de lo que sigues", "activity"
	case "resumen-dia":
		return "Resumen del día", "activity"
	case "propuesta":
		return "Propuesta", "git-compare"
	case "parado":
		return "Agente parado", "circle-pause"
	case "atascado":
		return "Cola de land atascada", "git-merge"
	case "tarea-espera":
		return "Tarea y su aprobación", "circle-pause"
	case "tarea-fallo":
		return "Falló una tarea", "triangle-alert"
	case "dependencia":
		return "Fallo en una dependencia", "shield-check"
	case "pase":
		return "Pase de congelación", "circle-pause"
	case "regla-saltada":
		return "Entró saltándose una regla", "triangle-alert"
	case "analisis-grave":
		return "Análisis de código", "shield-check"
	case "reporte":
		return "Reporte nuevo", "flag"
	case "apelacion":
		return "Apelación nueva", "gavel"
	case "sancion":
		return "Sanción en un proyecto", "gavel"
	case "retirada":
		return "Algo tuyo se ocultó o retiró", "eye-off"
	case "retirada-resuelta":
		return "Respuesta a tu apelación", "gavel"
	case "reporte-revisado":
		return "Reporte revisado", "flag"
	case "apelacion-resuelta":
		return "Respuesta a tu apelación", "gavel"
	case "bloqueo-org":
		return "Bloqueo en una organización", "ban"
	case "seguridad":
		return "Seguridad de tu cuenta", "shield-check"
	case "acceso":
		return "Acceso nuevo", "shield-check"
	case "solicitud-app":
		return "Solicitud de aplicación", "shield-check"
	case "visibilidad":
		return "Cambió quién puede verlo", "shield-check"
	case "auditoria-pausada":
		return "Envío de auditoría en pausa", "circle-pause"
	case "auditoria-descartada":
		return "Auditoría sin enviar descartada", "triangle-alert"
	case "auditoria-cambiada":
		return "Cambio en el envío de auditoría", "shield-check"
	}
	return k, "bell"
}

func NoticeVerb(kind string) string {
	switch kind {
	case "mention":
		return "te mencionó en"
	case "reply":
		return "te respondió en"
	case conv.NoticeAnswerAccepted:
		return "aceptó tu respuesta en"
	case conv.NoticeAnnouncement:
		return "anunció en"
	case conv.NoticeWelcome:
		return "te saluda en"
	case conv.NoticeDiscussionFollow:
		return "comentó en"
	case "review":
		// Solo los reparos crean este aviso (review.go).
		return "dejó un reparo en"
	case "review_ok":
		return "revisó sin reparos"
	case "review_request":
		return "te pidió revisar"
	case conv.NoticeFollowComment:
		return "comentó en"
	case conv.NoticeFollowVersion:
		return "subió una versión de"
	case conv.NoticeFollowMerged:
		return "unió"
	case conv.NoticeFollowClosed:
		return "cerró"
	case conv.NoticeFollowApproved:
		return "dio el visto bueno a"
	case conv.NoticeFollowChanges:
		return "pidió cambios en"
	case "assigned":
		return "te asignó"
	case "stale":
		return "avisa: sin actividad en"
	case "closed":
		return "cerró"
	case "reopened":
		return "reabrió"
	case "unblocked":
		return "desbloqueó"
	case "subs_done":
		return "cerró el último sub-issue de"
	case "sub_replaced":
		return "cambió el padre de un sub-issue de"
	case "dep_removed":
		return "quitó un bloqueo de"
	case conv.NoticePurgeRequest:
		return "pidió eliminar para siempre un texto tuyo en"
	case conv.NoticePurgeConfirm:
		return "pide que confirmes eliminar un texto en"
	}
	return "te citó en"
}

var (
	SnoozeDias  = [...]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"}
	SnoozeMeses = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
)

// snoozeLabel dice cuándo vuelve un aviso: «hoy 15:20», «mañana 9:00», «lun 28 dic 9:00».
func snoozeLabel(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	clock := t.Format("15:04")
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case day.Equal(today):
		return "hoy " + clock
	case day.Equal(today.AddDate(0, 0, 1)):
		return "mañana " + clock
	}
	return SnoozeDias[t.Weekday()] + " " + strconv.Itoa(t.Day()) + " " + SnoozeMeses[t.Month()-1] + " " + clock
}

// SnoozeLabel es la hora a la que vuelve un aviso pospuesto, para la lista y la vista previa.
func SnoozeLabel(t time.Time) string { return snoozeLabel(t, ui.Ahora()) }
