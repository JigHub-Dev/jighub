package web

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/onboarding"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

type ctxBadge struct{}

// withBadge pone en el contexto cuántas cosas nuevas esperan a la persona, para el contador de «Para mirar» de la cabecera.
func (s *Server) withBadge(r *http.Request) *http.Request {
	u, ok := s.currentUser(r)
	if !ok || authz.Narrowed(r.Context(), u.ID) { // cuenta lo de todas las organizaciones: no es de una sesión de una sola
		return r
	}
	// La cabecera es la misma en todas las páginas: cuenta lo de la propia persona en todas sus organizaciones, también en
	// una ruta que solo ve una (modo cloud). Las dos consultas filtran por su id; el resto de la petición no cambia de alcance.
	own := rls.Maintenance(r.Context(), "contadores de la cabecera: lo que espera a la propia persona, de todas sus organizaciones")
	total, ok := s.pendingCount(own, u)
	if !ok {
		return r
	}
	ctx := context.WithValue(r.Context(), ctxBadge{}, total)
	if u.IsInstanceAdmin { // quien administra ve cuántos reportes esperan en la cola de la instalación
		if m, err := s.q.CountOpenReportsOfInstance(own, badgeCap); err == nil {
			ctx = context.WithValue(ctx, ctxModBadge{}, int(m))
		}
	}
	return r.WithContext(ctx)
}

const (
	badgeCap    = ui.TallyMax + 1 // con esto basta para pintar «99+»
	badgeSample = 500             // lo que se mira de cada fuente antes de tener que leerlo todo
)

// pendingCount es cuánto espera a la persona, hasta badgeCap. Lo de proyectos que ya no lee no se suma: la lista no lo enseña.
func (s *Server) pendingCount(ctx context.Context, u store.User) (int, bool) {
	readers, me := notify.NewReader(s.q), actorOf(&u)
	var total int64
	// Primero una muestra; solo si se quedó corta y lo que se lee de ella no llega al tope, se lee todo.
	for _, sample := range []int32{badgeSample, math.MaxInt32} {
		rows, err := s.q.PendingForBadge(ctx, store.PendingForBadgeParams{UserID: u.ID, Tope: sample})
		if err != nil {
			return 0, false
		}
		var inbox, notices int64
		for _, row := range rows {
			if row.DeConv {
				notices += row.Total
			} else {
				inbox += row.Total
			}
		}
		total = 0
		for _, row := range rows {
			if row.ProjectID == nil || readers.Shows(ctx, me, row.Kind, row.ProjectID, nil) {
				if total += row.Total; total >= badgeCap {
					return badgeCap, true
				}
			}
		}
		if inbox < int64(sample) && notices < int64(sample) {
			break
		}
	}
	return int(total), true
}

type ctxModBadge struct{}

func modBadgeOf(ctx context.Context) int {
	n, _ := ctx.Value(ctxModBadge{}).(int)
	return n
}

func badgeOf(ctx context.Context) int {
	n, _ := ctx.Value(ctxBadge{}).(int)
	return n
}

// InboxItem es una fila de «Para mirar»: algo que espera a una persona.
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
	project  uuid.UUID // el del aviso, para los títulos de sus motivos
}

// InboxVM es el dato de la bandeja.
type InboxVM struct {
	Page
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
	Empty     bool           // no hay nada en ningún filtro: ni pendientes ni pospuestos
	Welcome   *WelcomeNotice // aviso de primeros pasos para una cuenta nueva (bienvenida.go)
	// StrongAuth son las organizaciones cuyos avisos no llegan por falta de un segundo factor (dospasos.go).
	StrongAuth []string
	Invited    int            // invitaciones que la persona tiene por contestar (la nube)
	Waiting    []InboxWaiting // «Se unirán solas» (paramirar_esperando.go); solo sin filtro de tipo
	PrevPage   string         // páginas de «Guardados» (paramirar_guardados.go); vacíos si no hay
	NextPage   string
	Question   *InboxQuestion // el aviso elegido es una pregunta que espera: se contesta en la vista previa (paramirar_preguntas.go)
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
var inboxTypes = conv.NoticeTypes

const inboxSaved = "guardados"

func validInboxTipo(t string) bool {
	if t == inboxSaved {
		return true
	}
	for _, x := range inboxTypes {
		if x.Key == t {
			return true
		}
	}
	return false
}

// inboxQuery arma la URL de la bandeja con sus filtros y la selección.
func inboxQuery(tipo, proyecto, n string) string {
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
		return "/para-mirar"
	}
	return "/para-mirar?" + v.Encode()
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

// previewSinRunner lo anota en la vista previa: se mira una vez por página, solo para el aviso elegido. tx 0: aún no entró.
func (s *Server) previewSinRunner(ctx context.Context, u store.User, p store.Project, pv *InboxPreview, texto string, tx uint64) {
	st, err := s.loadStatus(ctx, p)
	if err != nil || !st.sinRunner() || tx != 0 && st.stateOf(jigd.Record{Tx: tx}).Kind != "sin-probar" {
		return
	}
	if st.SinConexion {
		if tx != 0 {
			texto = jigd.SinMaquinas
		} else {
			texto = "Aquí todavía no se pueden conectar máquinas de pruebas: si se une, queda sin probar. " + jigd.QueEsVerde
		}
	}
	pv.SinPruebas = texto
	pv.PuedeConectar = s.authz.Can(ctx, actorOf(&u), authz.ProjectSettings, authz.ProjectRes(p))
}

func kindLabel(k string) (string, string) {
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
	case "tope-agente":
		return "Agente parado por un tope", "circle-pause"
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
		return "Resumen de Hoy", "activity"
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
	case "comentario-fragmento":
		return "Comentario en un fragmento", "message-square"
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

// noticeLink arma el enlace de un aviso de jighub. Los de propuesta se guardaron una época sin organización ni proyecto
// («/propuestas/N»): se completan con los del aviso.
func noticeLink(kind, href string, orgSlug, projectSlug *string) string {
	if kind == string(notify.KindProposal) && strings.HasPrefix(href, "/propuestas/") && orgSlug != nil && projectSlug != nil {
		return "/" + *orgSlug + "/" + *projectSlug + href
	}
	return href
}

// projectAt es el proyecto de una dirección «/org/proyecto».
func (s *Server) projectAt(ctx context.Context, href string) (store.Project, error) {
	orgSlug, slug, _ := strings.Cut(strings.TrimPrefix(href, "/"), "/")
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		return store.Project{}, err
	}
	return s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
}

// noticeHref lleva a la mención: la página de su asunto (cambio, issue, propuesta, discusión) y el comentario, como en /avisos.
func (s *Server) noticeHref(base, subjectKind, key string, comment *uuid.UUID) string {
	k, ok := s.conv.KindOf(subjectKind)
	if !ok {
		return base
	}
	h := base + k.Path(key)
	if comment != nil {
		h += "#c-" + comment.String()
	}
	return h
}

// loadInbox junta los avisos de jighub (aprobaciones, incidentes, reversiones, reparos y resúmenes) y las menciones de la
// conversación en una sola lista, de la más nueva a la más vieja.
func (s *Server) loadInbox(ctx context.Context, u store.User, withDone bool) (items, digests []InboxItem, err error) {
	rows, err := s.inboxRows(ctx, u.ID, withDone)
	if err != nil {
		return nil, nil, err
	}
	readers, me := notify.NewReader(s.q), actorOf(&u)
	for _, n := range rows {
		if !readers.Shows(ctx, me, n.Kind, n.ProjectID, n.Detail) {
			continue // perdió el acceso después: ni título ni extracto
		}
		it := inboxNotification(n)
		if it.Digest {
			digests = append(digests, it)
		} else {
			items = append(items, it)
		}
	}
	s.inboxTitles(ctx, items, digests)
	notices, err := s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 100})
	if err != nil {
		return nil, nil, err
	}
	ref := s.noticeRefs(ctx, u)
	for _, n := range notices {
		unread := !n.ReadAt.Valid
		if !unread && !withDone || !readers.Shows(ctx, me, n.Kind, &n.ProjectID, nil) {
			continue
		}
		items = append(items, s.inboxNotice(n, ref))
	}
	sortInbox(items)
	asksFirst(items)
	return items, digests, nil
}

// inboxNotification es la fila de un aviso de jighub, sin los títulos de sus motivos (inboxTitles).
func inboxNotification(n store.ListInboxRow) InboxItem {
	label, icon := kindLabel(n.Kind)
	it := InboxItem{Key: "a" + strconv.FormatInt(n.ID, 10), Kind: n.Kind, Label: label, Icon: icon, Title: n.Title, Body: n.Body, Href: noticeLink(n.Kind, n.Href, n.OrgSlug, n.ProjectSlug),
		At: n.UpdatedAt.Time, New: n.State == "nueva", Done: n.State == "hecha", Count: int(n.Count), Digest: notify.IsDigest(n.Kind),
		Group: conv.NoticeType(n.Kind), Saved: n.SavedAt.Valid, Informa: notify.Informational(n.Kind, n.Urgency)}
	it.Snoozed, it.Until = snoozeOf(n.SnoozedUntil, n.State == "hecha")
	if n.Tx != nil {
		it.Tx = uint64(*n.Tx)
	}
	if n.ProjectID != nil {
		it.project = *n.ProjectID
	}
	if n.ProjectSlug != nil && n.OrgSlug != nil {
		it.Project = ui.FullName(*n.OrgSlug, *n.ProjectSlug)
		it.ProjHref = "/" + it.Project
	}
	_ = json.Unmarshal(n.Detail, &it.Detail)
	number, _ := it.Detail["number"].(float64)
	it.Thread = n.Kind == string(notify.KindProposal) && n.ProjectID != nil && number > 0
	return it
}

// inboxNotice es la fila de una mención de la conversación; ref nombra su asunto (noticeRefs).
func (s *Server) inboxNotice(n store.ListNoticesForUserRow, ref func(uuid.UUID, string, string) string) InboxItem {
	unread := !n.ReadAt.Valid
	label, icon := kindLabel(n.Kind)
	base := "/" + n.OrgSlug + "/" + n.ProjectSlug
	it := InboxItem{Key: "m" + n.ID.String(), Kind: n.Kind, Label: label, Icon: icon, Title: n.FromName + " " + noticeVerb(n.Kind) + " " + ref(n.ProjectID, n.SubjectKind, n.SubjectKey),
		Body: n.Excerpt, Href: s.noticeHref(base, n.SubjectKind, n.SubjectKey, n.CommentID), Project: ui.FullName(n.OrgSlug, n.ProjectSlug), ProjHref: base, At: n.CreatedAt.Time, New: unread, Done: !unread,
		Group: conv.NoticeType(n.Kind), Saved: n.SavedAt.Valid, Informa: notify.Informational(n.Kind, "")}
	it.Snoozed, it.Until = snoozeOf(n.SnoozedUntil, !unread)
	it.Thread = s.conv.Silenceable(n.SubjectKind) && !purgeNotice(n.Kind)
	if n.Kind == conv.NoticeDiscussionFollow && n.SubjectKind == "issue" { // pidió cada comentario del issue
		it.Label, it.Group = "Comentario en un issue que sigues", "issue"
	}
	if n.Kind == conv.NoticeDiscussionFollow && n.SubjectKind == "discussion" && n.CommentID == nil { // conv/discusiones_temas.go
		it.Label, it.Title = "Discusión en algo que sigues", n.FromName+" abrió "+ref(n.ProjectID, n.SubjectKind, n.SubjectKey)
	}
	if n.Kind == "assigned" && n.SubjectKind == "proposal" {
		it.Label, it.Group = "Te asignaron una propuesta", "propuesta"
	}
	if purgeNotice(n.Kind) {
		it.Href = base + "/eliminaciones"
	}
	return it
}

// inboxTitles pone los títulos de los motivos: los avisos guardan el motivo del cambio, sin el título.
func (s *Server) inboxTitles(ctx context.Context, lists ...[]InboxItem) {
	var motives []motiveIn
	for _, list := range lists {
		for i := range list {
			// Los avisos de cuenta llegan sin comprobar que se lea el proyecto: se quedan sin título.
			if list[i].project != uuid.Nil && !notify.AboutAccount(notify.Kind(list[i].Kind)) {
				motives = append(motives, motiveIn{list[i].project, &list[i].Title}, motiveIn{list[i].project, &list[i].Body})
			}
		}
	}
	s.titleMotivesIn(ctx, motives)
}

// sortInbox ordena de lo más nuevo a lo más viejo, con lo hecho al final.
func sortInbox(items []InboxItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Done != items[j].Done {
			return !items[i].Done
		}
		return items[i].At.After(items[j].At)
	})
}

// noticeRefs da cómo nombrar el asunto de un aviso, con su tipo: «el cambio @3», «el issue #7», «la propuesta #2» y «la
// discusión «Título»» (o «la discusión #1» si el título no se puede dar: oculta, o quien lee ya no ve el proyecto).
func (s *Server) noticeRefs(ctx context.Context, u store.User) func(project uuid.UUID, kind, key string) string {
	var visible map[uuid.UUID]bool
	return func(project uuid.UUID, kind, key string) string {
		k, ok := s.conv.KindOf(kind)
		if !ok {
			return key
		}
		art := article(kind)
		if kind == "discussion" {
			if visible == nil {
				visible = map[uuid.UUID]bool{}
				ps, _ := s.visibleProjects(ctx, &u)
				for _, p := range ps {
					visible[p.ID] = true
				}
			}
			if visible[project] {
				if t := k.Title(ctx, s.q, project, key); t != "" {
					return art + k.Label + " «" + t + "»"
				}
			}
			return art + k.Ref(key)
		}
		return art + k.Label + " " + k.Ref(key)
	}
}

// article es el artículo del asunto de una conversación: «el issue», «la propuesta».
func article(kind string) string {
	if kind == "proposal" || kind == "discussion" {
		return "la "
	}
	return "el "
}

// MailSubject nombra para el correo el asunto de una conversación y da su ruta dentro del proyecto. Sin el título: el correo
// no copia de un asunto más que el comentario que avisa.
func (s *Server) MailSubject(kind, key string) (ref, path string) {
	k, ok := s.conv.KindOf(kind)
	if !ok {
		return "", ""
	}
	if kind == "discussion" {
		return article(kind) + k.Ref(key), k.Path(key)
	}
	return article(kind) + k.Label + " " + k.Ref(key), k.Path(key)
}

func noticeVerb(kind string) string {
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

func (s *Server) inbox(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, ok := s.inboxVM(w, r, u)
	if !ok {
		return
	}
	vm.Welcome = s.welcomeNotice(r, u)
	vm.StrongAuth = s.strongAuthPending(r.Context(), u)
	if invited, err := s.myInvites(r.Context(), u.ID); err == nil {
		vm.Invited = len(invited)
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, inboxPage(vm))
}

func (s *Server) inboxFragment(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, ok := s.inboxVM(w, r, u)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, inboxLive(vm))
}

func (s *Server) inboxVM(w http.ResponseWriter, r *http.Request, u store.User) (InboxVM, bool) {
	ctx := r.Context()
	q := r.URL.Query()
	showDone := q.Get("hechas") == "1"
	all, digests, err := s.loadInbox(ctx, u, showDone)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
		return InboxVM{}, false
	}
	saved, err := s.loadSaved(ctx, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus guardados", err.Error())
		return InboxVM{}, false
	}
	tipo, proyecto := q.Get("tipo"), q.Get("proyecto")
	if !validInboxTipo(tipo) {
		tipo = ""
	}
	names := map[string]bool{}
	for _, it := range slices.Concat(all, saved) {
		if it.Project != "" {
			names[it.Project] = true
		}
	}
	if !names[proyecto] {
		proyecto = ""
	}
	vm := InboxVM{Page: Page{Title: "Para mirar", User: &u, Active: "para-mirar", Crumbs: []Crumb{{Label: "Para mirar"}}}, Digests: digests,
		Tipo: tipo, Proyecto: proyecto, Presets: snoozePresets(ui.Ahora())}
	s.inboxFilters(&vm, all, saved, names)
	if tipo == "" {
		if vm.Waiting, err = s.inboxWaiting(ctx, u, proyecto); err != nil {
			s.logErr(r, err) // la bandeja sale igual, sin ese apartado
		}
	}
	listed := all
	if tipo == inboxSaved {
		var of []InboxItem
		for _, it := range saved {
			if inboxMatch(it, tipo, proyecto) {
				of = append(of, it)
			}
		}
		listed, vm.PrevPage, vm.NextPage = savedPage(of, proyecto, q.Get("pag"), q.Get("n"))
		s.inboxTitles(ctx, listed)
	}
	for _, it := range listed {
		if !inboxMatch(it, tipo, proyecto) {
			continue
		}
		if it.Snoozed {
			vm.Snoozed = append(vm.Snoozed, it)
		} else {
			vm.Items = append(vm.Items, it)
		}
	}
	sort.SliceStable(vm.Snoozed, func(i, j int) bool { return vm.Snoozed[i].Until.Before(vm.Snoozed[j].Until) })
	for _, it := range vm.Items {
		if it.New {
			vm.NewCount++
		}
	}
	if tipo == "" {
		vm.Items = foldRepeated(vm.Items, q.Get("n"))
	}
	vm.Empty = len(vm.Items) == 0 && len(vm.Snoozed) == 0 && len(saved) == 0 && tipo == "" && proyecto == ""
	sel := q.Get("n")
	if sel == "-" { // «no leído» deja la lista sin selección para que el aviso no se vea al instante
		vm.NParam = "-"
	}
	for _, list := range [][]InboxItem{vm.Items, vm.Snoozed} {
		for i := range list {
			if list[i].Key == sel {
				vm.Selected = &list[i]
			}
		}
	}
	if vm.Selected == nil && sel != "-" && len(vm.Items) > 0 {
		vm.Selected = &vm.Items[0]
	}
	if vm.Selected != nil {
		vm.NParam = vm.Selected.Key
		if !vm.Selected.Snoozed && sel == vm.Selected.Key && clickedInside(r) {
			s.markSeen(r, u, vm.Selected)
		}
		vm.Preview = s.inboxPreview(ctx, u, vm.Selected)
		s.inboxRefs(ctx, &vm)
		vm.Question = s.inboxQuestion(ctx, u, vm.Selected, inboxQuery(vm.Tipo, vm.Proyecto, ""))
	}
	return vm, true
}

// inboxMatch dice si un aviso pasa los filtros de tipo y de proyecto.
func inboxMatch(it InboxItem, tipo, proyecto string) bool {
	if proyecto != "" && it.Project != proyecto {
		return false
	}
	switch tipo {
	case "":
		return true
	case inboxSaved:
		return it.Saved
	}
	return it.Group == tipo
}

// inboxFilters arma las pestañas por tipo y el menú de proyectos con sus contadores. Cuenta lo que espera (ni hecho ni pospuesto);
// los contadores de tipo respetan el proyecto elegido y los de proyecto respetan el tipo elegido. «Guardados» cuenta todo lo
// guardado, que viene aparte en saved.
func (s *Server) inboxFilters(vm *InboxVM, all, saved []InboxItem, names map[string]bool) {
	byType := map[string]int{}
	byProject := map[string]int{}
	total, kept, totalProj := 0, 0, 0
	for _, it := range all {
		if it.Done || it.Snoozed {
			continue
		}
		if vm.Proyecto == "" || it.Project == vm.Proyecto {
			total++
			byType[it.Group]++
		}
		if vm.Tipo != inboxSaved && inboxMatch(it, vm.Tipo, "") {
			byProject[it.Project]++
			totalProj++
		}
	}
	for _, it := range saved {
		if inboxMatch(it, "", vm.Proyecto) {
			kept++
		}
		if vm.Tipo == inboxSaved {
			byProject[it.Project]++
			totalProj++
		}
	}
	tab := func(key, label string, n int) {
		if n == 0 && vm.Tipo != key {
			return
		}
		vm.Tabs = append(vm.Tabs, InboxTab{Label: label, Count: n, Href: inboxQuery(key, vm.Proyecto, ""), Current: vm.Tipo == key})
		if vm.Tipo == key {
			vm.TabNow = label
		}
	}
	tab("", "Todo", total)
	for _, t := range inboxTypes {
		tab(t.Key, t.Label, byType[t.Key])
	}
	tab(inboxSaved, "Guardados", kept)
	if len(names) < 2 {
		return
	}
	sorted := slices.SortedFunc(maps.Keys(names), func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	vm.Projects = append(vm.Projects, InboxProject{Name: "Todos los proyectos", Count: totalProj, Href: inboxQuery(vm.Tipo, "", ""), Current: vm.Proyecto == ""})
	for _, name := range sorted {
		if byProject[name] == 0 && vm.Proyecto != name {
			continue
		}
		vm.Projects = append(vm.Projects, InboxProject{Name: name, Count: byProject[name], Href: inboxQuery(vm.Tipo, name, ""), Current: vm.Proyecto == name})
	}
}

// snoozeOf lee la hora de «posponer»: pospuesto es lo que todavía no llegó a su hora y no está hecho.
func snoozeOf(t pgtype.Timestamptz, done bool) (bool, time.Time) {
	if !t.Valid || done {
		return false, time.Time{}
	}
	return t.Time.After(ui.Ahora()), t.Time
}

// snoozePresets son las opciones de «Posponer»: en una hora, mañana a las 9 y el lunes de la semana próxima a las 9
// (en la zona horaria del servidor, como el resto de las horas de la web).
func snoozePresets(now time.Time) []SnoozePreset {
	preset := func(key, label string) SnoozePreset {
		at, _ := notify.SnoozeAt(key, now)
		return SnoozePreset{Key: key, Label: label, At: at}
	}
	list := []SnoozePreset{preset(notify.SnoozeHour, "En 1 hora"), preset(notify.SnoozeTomorrow, "Mañana"), preset(notify.SnoozeWeek, "Semana próxima")}
	monday := list[2].At
	list[0].Hint, list[1].Hint = list[0].At.Format("15:04"), list[1].At.Format("15:04")
	list[2].Hint = snoozeDias[monday.Weekday()] + " " + strconv.Itoa(monday.Day()) + " " + snoozeMeses[monday.Month()-1] + ", 09:00"
	return list
}

var (
	snoozeDias  = [...]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"}
	snoozeMeses = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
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
	return snoozeDias[t.Weekday()] + " " + strconv.Itoa(t.Day()) + " " + snoozeMeses[t.Month()-1] + " " + clock
}

// SnoozeLabel es la hora a la que vuelve un aviso pospuesto, para la lista y la vista previa.
func SnoozeLabel(t time.Time) string { return snoozeLabel(t, ui.Ahora()) }

// clickedInside dice si la petición la hizo un clic dentro de jighub (htmx la marca con HX-Boosted, una cabecera que un enlace de
// fuera no puede poner). Solo entonces un GET da algo por visto.
func clickedInside(r *http.Request) bool { return r.Header.Get("HX-Boosted") == "true" }

// markSeen pasa a «vista» el aviso que se abre (no a «hecha»: eso lo decide la persona).
func (s *Server) markSeen(r *http.Request, u store.User, it *InboxItem) {
	if !it.New || !strings.HasPrefix(it.Key, "a") {
		return
	}
	if id, err := strconv.ParseInt(it.Key[1:], 10, 64); err == nil {
		_ = s.q.MarkNotificationSeen(r.Context(), store.MarkNotificationSeenParams{ID: id, UserID: u.ID})
		it.New = false
	}
}

// inboxRefs pone las referencias automáticas del proyecto en el título y el motivo de la vista previa.
func (s *Server) inboxRefs(ctx context.Context, vm *InboxVM) {
	if vm.Selected.ProjHref == "" {
		return
	}
	p, err := s.projectAt(ctx, vm.Selected.ProjHref)
	if err != nil {
		return
	}
	rules := s.conv.Autolinks(rls.WithOrg(ctx, p.OrgID), p.ID)
	if len(rules) == 0 {
		return
	}
	vm.TitleRich = autolinked(vm.Selected.Title, rules)
	if vm.Preview != nil && vm.Preview.Motive != "" {
		vm.Preview.MotiveRich = autolinked(vm.Preview.Motive, rules)
	}
}

// previewFiles es cuántos archivos de un cambio enseña la vista previa.
const previewFiles = 12

// inboxPreview arma el panel de la derecha: el cambio al que se refiere el aviso, con su motivo y sus archivos.
func (s *Server) inboxPreview(ctx context.Context, u store.User, it *InboxItem) *InboxPreview {
	if it.Kind == string(notify.KindProposal) {
		return s.proposalPreview(ctx, u, it)
	}
	if it.Tx == 0 || it.ProjHref == "" {
		return nil
	}
	p, err := s.projectAt(ctx, it.ProjHref)
	if err != nil {
		return nil
	}
	pv := &InboxPreview{}
	s.previewSinRunner(ctx, u, p, pv, jigd.SinRunner, it.Tx)
	if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(it.Tx)}); err == nil {
		pv.Agent, pv.Motive, pv.Task = rec.Agent, rec.Motive, rec.Task
		s.titleMotives(ctx, p.ID, &pv.Motive)
	}
	d, err := memo(s.cache, "stat:"+jigKey(p)+":"+strconv.FormatUint(it.Tx, 10), forever, func() (jigd.Diff, error) {
		d, err := s.jd.StatHead(ctx, p.JigdProject, it.Tx, "", previewFiles)
		d.Files = slices.Clone(d.Files[:min(len(d.Files), previewFiles)]) // un jig anterior a `limit` los da todos
		return d, err
	})
	if err == nil {
		pv.Added, pv.Remove, pv.Files = d.Added, d.Removed, d.Files
		pv.Hidden = d.Matching - len(d.Files)
	}
	return pv
}

// proposalPreview es la vista previa de un aviso de propuesta: quién la hizo, de qué trata y qué archivos toca.
func (s *Server) proposalPreview(ctx context.Context, u store.User, it *InboxItem) *InboxPreview {
	n, _ := it.Detail["number"].(float64)
	if n < 1 || it.ProjHref == "" {
		return nil
	}
	p, err := s.projectAt(ctx, it.ProjHref)
	if err != nil {
		return nil
	}
	pr, err := s.props.Get(ctx, p, int(n))
	if err != nil {
		return nil
	}
	pv := &InboxPreview{Agent: pr.Author.Handle, Motive: "#" + strconv.Itoa(pr.Number) + " " + pr.Title + " (" + proposals.StateWord(pr.State) + ")", Added: pr.Added, Remove: pr.Removed}
	if pr.State == proposals.StateOpen {
		s.previewSinRunner(ctx, u, p, pv, "No hay ningún runner conectado: si se une, queda sin probar.", 0)
	}
	if cs, err := s.props.Files(ctx, pr, 0); err == nil {
		for _, c := range cs {
			pv.Files = append(pv.Files, jigd.FileDiff{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Added: c.Added, Removed: c.Removed, Binary: c.Binary})
		}
		if len(pv.Files) > 12 {
			pv.Hidden = len(pv.Files) - 12
			pv.Files = pv.Files[:12]
		}
	}
	return pv
}

// inboxKey es la clave de una fila de la bandeja: a<id> (aviso de jighub) o m<uuid> (mención de la conversación).
type inboxKey struct {
	notice bool
	id     int64
	nid    uuid.UUID
}

func parseInboxKey(k string) (inboxKey, bool) {
	switch {
	case strings.HasPrefix(k, "a"):
		if id, err := strconv.ParseInt(k[1:], 10, 64); err == nil {
			return inboxKey{id: id}, true
		}
	case strings.HasPrefix(k, "m"):
		if id, err := uuid.Parse(k[1:]); err == nil {
			return inboxKey{notice: true, nid: id}, true
		}
	}
	return inboxKey{}, false
}

// inboxBack devuelve a la lista con los filtros que traía el formulario. `n` es la selección: vacío elige la primera.
func inboxBack(w http.ResponseWriter, r *http.Request, n string) {
	tipo, proyecto := r.PostFormValue("tipo"), r.PostFormValue("proyecto")
	if !validInboxTipo(tipo) {
		tipo = ""
	}
	if len(proyecto) > 200 {
		proyecto = ""
	}
	http.Redirect(w, r, inboxQuery(tipo, proyecto, n), http.StatusSeeOther)
}

// key es el aviso para las acciones de internal/notify, las mismas de la API.
func (k inboxKey) key() notify.Key {
	if k.notice {
		return notify.Key{Mention: k.nid}
	}
	return notify.Key{ID: k.id}
}

func (s *Server) inboxDone(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		_ = notify.Done(r.Context(), s.q, u.ID, k.key())
	}
	inboxBack(w, r, "")
}

// inboxSnooze pospone un aviso: sale de la lista y del contador y vuelve a la hora elegida.
func (s *Server) inboxSnooze(w http.ResponseWriter, r *http.Request, u store.User) {
	k, ok := parseInboxKey(r.PathValue("id"))
	if until, known := notify.SnoozeAt(r.PostFormValue("hasta"), ui.Ahora()); ok && known {
		_ = notify.Snooze(r.Context(), s.q, u.ID, k.key(), until)
	}
	inboxBack(w, r, "")
}

// inboxWake devuelve ahora un aviso pospuesto.
func (s *Server) inboxWake(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		_ = notify.Wake(r.Context(), s.q, u.ID, k.key())
		inboxBack(w, r, r.PathValue("id"))
		return
	}
	inboxBack(w, r, "")
}

// inboxUnread vuelve a «nuevo» un aviso visto o cerrado. La lista queda sin selección para que no se vea de nuevo al instante.
func (s *Server) inboxUnread(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		_ = notify.Unread(r.Context(), s.q, u.ID, k.key())
	}
	inboxBack(w, r, "-")
}

// inboxSave guarda un aviso (guardar=1) o lo suelta (guardar=0). Lo guardado no se cierra con «Marcar todo como hecho».
func (s *Server) inboxSave(w http.ResponseWriter, r *http.Request, u store.User) {
	saved := r.PostFormValue("guardar") == "1"
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		_ = notify.Save(r.Context(), s.q, u.ID, k.key(), saved)
		inboxBack(w, r, r.PathValue("id"))
		return
	}
	inboxBack(w, r, "")
}

// inboxMute silencia la conversación del aviso: se cierra y no vuelve a avisar, salvo mención directa. Un aviso que no es de
// una conversación se queda como está.
func (s *Server) inboxMute(w http.ResponseWriter, r *http.Request, u store.User) {
	if k, ok := parseInboxKey(r.PathValue("id")); ok {
		_ = s.conv.MuteNotice(r.Context(), u.ID, k.key(), true)
	}
	inboxBack(w, r, "")
}

// inboxAllDone cierra lo que muestra la lista con sus filtros; lo guardado y lo pospuesto se queda.
func (s *Server) inboxAllDone(w http.ResponseWriter, r *http.Request, u store.User) {
	tipo, proyecto := r.PostFormValue("tipo"), r.PostFormValue("proyecto")
	all, _, err := s.loadInbox(r.Context(), u, false)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
		return
	}
	var keys []notify.Key
	for _, it := range all {
		if it.Done || it.Snoozed || it.Saved || !inboxMatch(it, tipo, proyecto) {
			continue
		}
		if k, ok := parseInboxKey(it.Key); ok {
			keys = append(keys, k.key())
		}
	}
	_ = notify.DoneAll(r.Context(), s.q, u.ID, keys)
	inboxBack(w, r, "")
}

var _ = notify.KindApproval

// purgeNotice dice si un aviso es de una eliminación pedida: lleva a la página de eliminaciones del proyecto.
func purgeNotice(kind string) bool {
	return kind == conv.NoticePurgeRequest || kind == conv.NoticePurgeConfirm
}
