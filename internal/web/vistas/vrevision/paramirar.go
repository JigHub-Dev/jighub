package vrevision

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/onboarding"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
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
	Unchecked bool // algún aviso quedó fuera sin poder comprobar su permiso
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

// itemLabel es el tipo de la fila en el idioma de quien mira; de la tabla de abajo, solo las propuestas tienen los dos.
func itemLabel(ctx context.Context, it InboxItem) string {
	if it.Kind == "propuesta" {
		return textos.ProyectoVariosPropuesta.T(ctx)
	}
	return it.Label
}

// KindLabel es el nombre de la clase de un aviso, en el idioma de ctx, y su icono.
func KindLabel(ctx context.Context, k string) (string, string) {
	switch k {
	case "aprobacion":
		return textos.AvisosClaseAprobacion.T(ctx), "shield-check"
	case "despliegue":
		return textos.AvisosClaseDespliegue.T(ctx), "globe"
	case onboarding.KindImportRetired:
		return textos.AvisosClaseImportCancelada.T(ctx), "folders"
	case "historia":
		return textos.AvisosClaseHistoria.T(ctx), "activity"
	case "decision":
		return textos.AvisosClaseDecision.T(ctx), "gavel"
	case "incidente":
		return textos.AvisosClaseIncidente.T(ctx), "triangle-alert"
	case "reversion":
		return textos.AvisosClaseReversion.T(ctx), "undo-2"
	case "reparo":
		return textos.AvisosClaseReparos.T(ctx), "message-square"
	case "reparacion":
		return textos.AvisosClaseReparacion.T(ctx), "undo-2"
	case "espacio":
		return textos.AvisosClaseEspacio.T(ctx), "folders"
	case "clave":
		return textos.AvisosClaseClave.T(ctx), "key-round"
	case "caducidad":
		return textos.AvisosClaseCaducidad.T(ctx), "key-round"
	case "repeticion":
		return textos.AvisosClaseRepeticion.T(ctx), "circle-pause"
	case "regla":
		return textos.AvisosClaseRegla.T(ctx), "circle-pause"
	case "cola-agentes":
		return textos.AvisosClaseColaAgentes.T(ctx), "enjambre"
	case "apartada":
		return textos.AvisosClaseApartada.T(ctx), "circle-dot"
	case "wiki-sugerencia":
		return textos.AvisosClaseWiki.T(ctx), "git-compare"
	case "ofrecimiento":
		return textos.AvisosClaseOfrecimiento.T(ctx), "users"
	case "reconocimiento":
		return textos.AvisosClaseReconocimiento.T(ctx), "users"
	case "primera-contribucion":
		return textos.AvisosClaseEspera.T(ctx), "clock"
	case "afecta-fuera":
		return textos.AvisosClaseAfectaFuera.T(ctx), "git-compare"
	case "filtro":
		return textos.AvisosClaseFiltro.T(ctx), "funnel"
	case "vence":
		return textos.AvisosClaseVence.T(ctx), "circle-dot"
	case "pregunta":
		return textos.AvisosClasePregunta.T(ctx), "message-square"
	case "enjambre-atascado":
		return textos.AvisosClaseEnjambre.T(ctx), "triangle-alert"
	case "recordatorio":
		return textos.AvisosClaseRecordatorio.T(ctx), "clock"
	case "agente-atascado":
		return textos.AvisosClaseAgenteAtascado.T(ctx), "circle-pause"
	case "tope-agente": // el mismo tipo avisa de un tope, de una parada hecha por una persona y de una pausa
		return textos.AvisosClaseTopeAgente.T(ctx), "circle-pause"
	case "presupuesto":
		return textos.AvisosClasePresupuesto.T(ctx), "chart-column"
	case "version-nueva":
		return textos.AvisosClaseVersionNueva.T(ctx), "tag"
	case "marcador-movido":
		return textos.AvisosClaseMarcador.T(ctx), "bookmark"
	case "ruta-cambiada":
		return textos.AvisosClaseRuta.T(ctx), "eye"
	case "busqueda-nueva":
		return textos.AvisosClaseBusqueda.T(ctx), "search"
	case "reporte-seguridad":
		return textos.AvisosClaseReporteSeguridad.T(ctx), "shield-check"
	case "webhook-pausado":
		return textos.AvisosClaseWebhook.T(ctx), "circle-pause"
	case "espejo-fallido":
		return textos.AvisosClaseEspejo.T(ctx), "triangle-alert"
	case "mencion", "mention":
		return textos.AvisosClaseMencion.T(ctx), "message-square"
	case conv.NoticePurgeRequest:
		return textos.AvisosClasePidenEliminar.T(ctx), "trash-2"
	case conv.NoticePurgeConfirm:
		return textos.AvisosClasePorConfirmar.T(ctx), "trash-2"
	case "reply":
		return textos.AvisosClaseRespuesta.T(ctx), "message-square"
	case conv.NoticeAnswerAccepted:
		return textos.AvisosClaseAceptada.T(ctx), "circle-check"
	case conv.NoticeAnnouncement:
		return textos.AvisosClaseAnuncio.T(ctx), "message-square"
	case conv.NoticeWelcome:
		return textos.AvisosClaseSaludo.T(ctx), "message-square"
	case "ref":
		return textos.AvisosClaseReferencia.T(ctx), "link"
	case conv.NoticeDiscussionFollow:
		return textos.AvisosClaseSigueDiscusion.T(ctx), "message-square"
	case "review", "review_ok":
		return textos.AvisosClaseRevision.T(ctx), "eye"
	case "review_request":
		return textos.AvisosClasePidenRevisar.T(ctx), "eye"
	case conv.NoticeFollowComment:
		return textos.AvisosClaseSigueComentario.T(ctx), "message-square"
	case conv.NoticeFollowVersion:
		return textos.AvisosClaseSigueVersion.T(ctx), "git-compare"
	case conv.NoticeFollowMerged:
		return textos.AvisosClaseSigueUnida.T(ctx), "git-merge"
	case conv.NoticeFollowClosed:
		return textos.AvisosClaseSigueCerrada.T(ctx), "circle-check"
	case conv.NoticeFollowApproved:
		return textos.AvisosClaseSigueAprobada.T(ctx), "circle-check"
	case conv.NoticeFollowChanges:
		return textos.AvisosClaseSigueCambios.T(ctx), "eye"
	case "assigned":
		return textos.AvisosClaseAsignado.T(ctx), "circle-dot"
	case "stale":
		return textos.AvisosClaseSinActividad.T(ctx), "circle-dot"
	case "closed":
		return textos.AvisosClaseCerrado.T(ctx), "circle-check"
	case "reopened":
		return textos.AvisosClaseReabierto.T(ctx), "refresh-cw"
	case "unblocked":
		return textos.AvisosClaseDesbloqueado.T(ctx), "circle-check"
	case "subs_done":
		return textos.AvisosClaseSubHechos.T(ctx), "circle-check"
	case "sub_replaced":
		return textos.AvisosClaseSubMovido.T(ctx), "list-tree"
	case "dep_removed":
		return textos.AvisosClaseSinBloqueo.T(ctx), "list-tree"
	case "issue-abierto":
		return textos.AvisosClaseIssuesNuevos.T(ctx), "circle-dot"
	case "resumen-tarea":
		return textos.AvisosClaseResumenTarea.T(ctx), "enjambre"
	case "digest-seguidos":
		return textos.AvisosClaseResumenSeguidos.T(ctx), "activity"
	case "resumen-dia":
		return textos.AvisosClaseResumenDia.T(ctx), "activity"
	case "propuesta":
		return textos.AvisosClasePropuesta.T(ctx), "git-compare"
	case "parado":
		return textos.AvisosClaseParado.T(ctx), "circle-pause"
	case "atascado":
		return textos.AvisosClaseAtascado.T(ctx), "git-merge"
	case "tarea-espera":
		return textos.AvisosClaseTareaEspera.T(ctx), "circle-pause"
	case "tarea-fallo":
		return textos.AvisosClaseTareaFallo.T(ctx), "triangle-alert"
	case "dependencia":
		return textos.AvisosClaseDependencia.T(ctx), "shield-check"
	case "pase":
		return textos.AvisosClasePase.T(ctx), "circle-pause"
	case "regla-saltada":
		return textos.AvisosClaseReglaSaltada.T(ctx), "triangle-alert"
	case "analisis-grave":
		return textos.AvisosClaseAnalisis.T(ctx), "shield-check"
	case "reporte":
		return textos.AvisosClaseReporte.T(ctx), "flag"
	case "apelacion":
		return textos.AvisosClaseApelacion.T(ctx), "gavel"
	case "sancion":
		return textos.AvisosClaseSancion.T(ctx), "gavel"
	case "retirada":
		return textos.AvisosClaseRetirada.T(ctx), "eye-off"
	case "retirada-resuelta":
		return textos.AvisosClaseApelacionResuelta.T(ctx), "gavel"
	case "reporte-revisado":
		return textos.AvisosClaseReporteRevisado.T(ctx), "flag"
	case "apelacion-resuelta":
		return textos.AvisosClaseApelacionResuelta.T(ctx), "gavel"
	case "bloqueo-org":
		return textos.AvisosClaseBloqueoOrg.T(ctx), "ban"
	case "seguridad":
		return textos.AvisosClaseSeguridad.T(ctx), "shield-check"
	case "acceso":
		return textos.AvisosClaseAcceso.T(ctx), "shield-check"
	case "solicitud-app":
		return textos.AvisosClaseSolicitudApp.T(ctx), "shield-check"
	case "visibilidad":
		return textos.AvisosClaseVisibilidad.T(ctx), "shield-check"
	case "auditoria-pausada":
		return textos.AvisosClaseAuditoriaPausada.T(ctx), "circle-pause"
	case "auditoria-descartada":
		return textos.AvisosClaseAuditoriaDescartada.T(ctx), "triangle-alert"
	case "auditoria-cambiada":
		return textos.AvisosClaseAuditoriaCambiada.T(ctx), "shield-check"
	}
	return k, "bell"
}

// NoticeVerb es lo que hizo quien causó una mención, en el idioma de ctx.
func NoticeVerb(ctx context.Context, kind string) string {
	if verb, ok := notify.FollowVerb(kind); ok {
		return verb.T(ctx)
	}
	switch kind {
	case "mention":
		return textos.EnjambreAgentesVerboMenciono.T(ctx)
	case "reply":
		return textos.EnjambreAgentesVerboRespondio.T(ctx)
	case conv.NoticeAnswerAccepted:
		return textos.EnjambreAgentesVerboAcepto.T(ctx)
	case conv.NoticeAnnouncement:
		return textos.EnjambreAgentesVerboAnuncio.T(ctx)
	case conv.NoticeWelcome:
		return textos.EnjambreAgentesVerboSaluda.T(ctx)
	case conv.NoticeDiscussionFollow:
		return textos.EnjambreAccesoVerboComento.T(ctx)
	case "review":
		// Solo los reparos crean este aviso (review.go).
		return textos.EnjambreAgentesVerboReparo.T(ctx)
	case "review_ok":
		return textos.EnjambreAgentesVerboRevisoOk.T(ctx)
	case "review_request":
		return textos.EnjambreAgentesVerboPidioRevisar.T(ctx)
	case "assigned":
		return textos.AvisosVerboAsigno.T(ctx)
	case "stale":
		return textos.EnjambreAgentesVerboSinActividad.T(ctx)
	case "closed":
		return textos.EnjambreAccesoVerboCerro.T(ctx)
	case "reopened":
		return textos.AvisosVerboReabrio.T(ctx)
	case "unblocked":
		return textos.AvisosVerboDesbloqueo.T(ctx)
	case "subs_done":
		return textos.AvisosVerboCerroSub.T(ctx)
	case "sub_replaced":
		return textos.AvisosVerboCambioPadre.T(ctx)
	case "dep_removed":
		return textos.AvisosVerboQuitoBloqueo.T(ctx)
	case conv.NoticePurgeRequest:
		return textos.EnjambreAgentesVerboPidioBorrar.T(ctx)
	case conv.NoticePurgeConfirm:
		return textos.EnjambreAgentesVerboPideConfirma.T(ctx)
	}
	return textos.AvisosVerboCito.T(ctx)
}

var (
	snoozeDias  = [...]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"}
	snoozeMeses = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
)

// SnoozeDay es el día de la semana y del mes: «lun 28 dic».
func SnoozeDay(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) != idioma.ES {
		return t.Format("Mon, Jan 2")
	}
	return snoozeDias[t.Weekday()] + " " + strconv.Itoa(t.Day()) + " " + snoozeMeses[t.Month()-1]
}

// snoozeLabel dice cuándo vuelve un aviso: «hoy 15:20», «mañana 9:00», «lun 28 dic 9:00».
func snoozeLabel(ctx context.Context, t, now time.Time) string {
	t, now = t.Local(), now.Local()
	clock := t.Format("15:04")
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case day.Equal(today):
		return textos.AvisosHoyHora.T(ctx, clock)
	case day.Equal(today.AddDate(0, 0, 1)):
		return textos.AvisosMananaHora.T(ctx, clock)
	}
	return SnoozeDay(ctx, t) + " " + clock
}

// SnoozeLabel es la hora a la que vuelve un aviso pospuesto, para la lista y la vista previa.
func SnoozeLabel(ctx context.Context, t time.Time) string { return snoozeLabel(ctx, t, ui.Ahora()) }
