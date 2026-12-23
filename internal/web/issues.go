package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issueload"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/notify"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/web/static"
	"jighub/internal/webhooks"
)

// Issues en la web. La conversación, las reacciones, las etiquetas y los avisos son los de conversation.go (sujeto «issue»);
// aquí van las pantallas de lista, detalle, tablero, hitos y las acciones de cada issue. Permisos, todos por Can():
//   - leer: project.read (lo resuelve s.project)
//   - abrir un issue, comentar, reaccionar, editar lo propio, cerrar y reabrir lo propio: project.comment
//     (reabrir y reescribir lo propio tienen además los límites de D36: issues.RightsOf)
//   - triaje (etiquetas, asignados, hito, tipo, columna, bloqueo, cerrar y reabrir lo ajeno, hitos): project.land
//   - en un issue bloqueado solo comentan quienes tienen project.land

func init() {
	for k, v := range map[string][2]string{
		"issue-creado":          {"ok", "Issue abierto."},
		"issue-cerrado":         {"ok", "Issue cerrado."},
		"issue-reabierto":       {"ok", "Issue reabierto."},
		"issue-fallo":           {"peligro", "No pudimos abrir el issue. Es un fallo nuestro; lo que escribiste sigue aquí. Mira la lista de issues antes de repetirlo."},
		"issue-titulo":          {"aviso", "El título debe tener entre 1 y 200 caracteres."},
		"issue-motivo":          {"aviso", "Elige cómo se cierra: resuelto, no se hará o duplicado."},
		"issue-duplicado":       {"aviso", "Un duplicado debe indicar de qué issue es copia, por ejemplo #7, y ese issue debe existir."},
		"issue-estado":          {"aviso", "El issue ya estaba en ese estado."},
		"issue-asignado":        {"aviso", "No encontré a esa persona o agente entre quienes participan en el proyecto o tienen acceso."},
		"issue-agente-nombre":   {"aviso", "Ese nombre no sirve para un agente: usa el que pondrás en JIG_AGENT, sin espacios."},
		"issue-sin-acceso":      {"aviso", "Asignado, pero ese agente todavía no tiene acceso a este proyecto: dale acceso en Ajustes para que pueda trabajarlo."},
		"issue-bloqueado":       {"aviso", "La conversación está bloqueada: solo quien mantiene el proyecto puede comentar."},
		"issue-sin-plantilla":   {"aviso", "Este proyecto no admite issues en blanco: elige una de sus plantillas."},
		"issue-hito":            {"aviso", "Ese hito no existe."},
		"issue-tipo":            {"aviso", "Ese tipo de issue ya no existe."},
		"issue-estimacion":      {"aviso", "Una estimación es un número de 0 a 999, o una talla si el proyecto estima en tallas."},
		"issue-fecha":           {"aviso", "La fecha límite es un día AAAA-MM-DD."},
		"issue-sin-estimar":     {"aviso", "Este proyecto no usa estimaciones."},
		"issue-importando":      {"aviso", "Se están trayendo los issues de otra instalación a este proyecto. Espera a que termine."},
		"issue-fijado":          {"ok", "Issue fijado arriba de la lista."},
		"issue-desfijado":       {"ok", "Issue desfijado."},
		"issue-fijar-tope":      {"aviso", "Ya hay 3 issues fijados en este proyecto. Desfija uno para fijar este."},
		"issue-suscrito":        {"ok", "Te suscribiste: recibirás los avisos de este issue."},
		"issue-cada-comentario": {"ok", "Te avisaremos de cada comentario de este issue."},
		"issue-silenciado":      {"ok", "Issue silenciado. Solo te avisaremos si te asignan o te mencionan."},
		"cola-puesto":           {"ok", "En la cola: un agente puede tomarlo."},
		"cola-sacado":           {"ok", "Fuera de la cola."},
		"cola-soltado":          {"ok", "Soltado: vuelve a la cola."},
		"cola-movido":           {"ok", "Orden de la cola guardado."},
		"cola-tope":             {"ok", "Tope guardado."},
		"cola-tope-mal":         {"aviso", "El tope son números enteros: tokens declarados y minutos (hasta 43200). Vacío o 0 lo quita."},
		"cola-pausada":          {"ok", "Reparto pausado: nadie toma más."},
		"cola-reanudada":        {"ok", "La cola vuelve a repartir."},
		"cola-devueltos":        {"ok", "Devueltos a la cola, con intentos nuevos."},
		"cola-devueltos-parte":  {"aviso", "Alguno no se devolvió: cambió su texto o ya no está en la cola. El resto sí."},
		"cola-devolver-marca":   {"aviso", "Marca los que quieras devolver, hasta 100."},
		"cola-capacidad":        {"aviso", "Cada capacidad es una palabra de hasta 30 letras o números; como mucho 10 por issue."},
		"cola-motivo":           {"aviso", "Di en pocas palabras por qué lo sueltas (hasta 200 caracteres)."},
		"cola-no":               {"aviso", "Ese issue ya no está en la cola o no lo tiene ese agente."},
		"cola-llena":            {"aviso", "La cola de este proyecto está llena."},
		"cola-borrado":          {"ok", "Texto del intento borrado. El intento sigue contando."},
		"cola-confirma":         {"aviso", "Marca la casilla para borrar el texto del intento."},
		"cola-sin-intento":      {"aviso", "Ese intento no existe o ya se borró lo que decía."},
		"pregunta-respondida":   {"ok", "Respuesta enviada: el agente la recogerá."},
		"pregunta-corregida":    {"ok", "La pregunta ya había vencido: tu respuesta quedó como corrección y se avisó al agente."},
		"pregunta-vista":        {"ok", "Anotado como visto. No cuenta como respuesta ni como aprobación."},
		"pregunta-vacia":        {"aviso", "Elige una opción o escribe la respuesta (hasta 2000 caracteres)."},
		"pregunta-cerrada":      {"aviso", "Esa pregunta ya no espera respuesta."},
		"pregunta-borrada":      {"ok", "Pregunta borrada para siempre."},
		"pregunta-confirma":     {"aviso", "Marca la casilla para borrar la pregunta."},
		"hito-ok":               {"ok", "Hito guardado."},
		"hito-pasadas":          {"ok", "Hito cerrado y sus issues abiertas movidas."},
		"hito-destino":          {"aviso", "Las abiertas pasan a otro hito abierto del proyecto, o se quedan sin hito."},
		"hito-pasar-tope":       {"aviso", "Hay demasiadas issues abiertas para pasarlas de una vez: muévelas en tandas desde la lista de issues."},
		"hito-borrado":          {"ok", "Hito borrado. Sus issues quedaron sin hito."},
		"hito-titulo":           {"aviso", "El título del hito debe tener entre 1 y 80 caracteres y no puede llevar comillas ni comas."},
		"hito-fecha":            {"aviso", "La fecha del hito se escribe AAAA-MM-DD."},
		"hito-repetido":         {"aviso", "Ya hay un hito con ese título."},
		"hito-orden":            {"aviso", "No se movió: esa issue ya no está abierta en este hito."},
		"hito-orden-tope":       {"aviso", "Este hito tiene demasiadas issues abiertas para ordenarlas a mano."},
		"lote-ok":               {"ok", "Hecho."},
		"lote-nada":             {"aviso", "Marca al menos un issue."},
		"lote-parcial":          {"aviso", "Se aplicó a los que podía; los demás ya estaban así o no existen."},
	} {
		flashTexts[k] = v
	}
}

func issueSubject(ref ProjectRef, n int) conv.Subject { return issues.Subject(convProject(ref), n) }

func issueNum(r *http.Request) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(r.PathValue("n"), "#"))
	return n, err == nil && n > 0
}

func issueBase(ref ProjectRef, n int) string { return ref.Base() + "/issues/" + strconv.Itoa(n) }

// issueFlash traduce un error del servicio a un código de aviso.
func issueFlash(err error) string {
	switch {
	case errors.Is(err, issues.ErrTitle):
		return "issue-titulo"
	case errors.Is(err, issues.ErrImporting):
		return "issue-importando"
	case errors.Is(err, issues.ErrReason):
		return "issue-motivo"
	case errors.Is(err, issues.ErrQueueReason):
		return "cola-motivo"
	case errors.Is(err, issues.ErrQueueSkill):
		return "cola-capacidad"
	case errors.Is(err, issues.ErrQueueCap):
		return "cola-tope-mal"
	case errors.Is(err, issues.ErrNotQueued), errors.Is(err, issues.ErrNotHolder), errors.Is(err, issues.ErrPriority):
		return "cola-no"
	case errors.Is(err, issues.ErrQueueFull):
		return "cola-llena"
	case errors.Is(err, issues.ErrNoAttempt):
		return "cola-sin-intento"
	case errors.Is(err, issues.ErrDuplicate):
		return "issue-duplicado"
	case errors.Is(err, issues.ErrState):
		return "issue-estado"
	case errors.Is(err, issues.ErrConverted):
		return "issue-convertido"
	case errors.Is(err, issues.ErrAssignee):
		return "issue-asignado"
	case errors.Is(err, issues.ErrAgentName):
		return "issue-agente-nombre"
	case errors.Is(err, issues.ErrPinLimit):
		return "issue-fijar-tope"
	case errors.Is(err, issues.ErrMilestone):
		return "issue-hito"
	case errors.Is(err, issues.ErrMilestoneMoveTo):
		return "hito-destino"
	case errors.Is(err, issues.ErrMilestoneMoveMax):
		return "hito-pasar-tope"
	case errors.Is(err, issues.ErrType):
		return "issue-tipo"
	case errors.Is(err, issues.ErrEstimate):
		return "issue-estimacion"
	case errors.Is(err, issues.ErrEstimatesOff):
		return "issue-sin-estimar"
	case errors.Is(err, issues.ErrDue):
		return "issue-fecha"
	case errors.Is(err, issues.ErrMilestoneTit):
		return "hito-titulo"
	case errors.Is(err, issues.ErrMilestoneDue):
		return "hito-fecha"
	case errors.Is(err, issues.ErrMilestoneDup):
		return "hito-repetido"
	case errors.Is(err, issues.ErrLocked):
		return "issue-bloqueado"
	case errors.Is(err, issues.ErrAuthorLocked):
		return "issue-autor-bloqueado"
	case errors.Is(err, issues.ErrAuthorClosed):
		return "issue-autor-cerrado"
	case errors.Is(err, issues.ErrAuthorReason):
		return "issue-autor-motivo"
	case errors.Is(err, issues.ErrAuthorEdit):
		return "issue-autor-comentario"
	case errors.Is(err, issues.ErrAuthorMoved):
		return "issue-autor-movido"
	case errors.Is(err, issues.ErrNotAuthor):
		return "nopuedes"
	case errors.Is(err, issues.ErrSelfRelation):
		return "rel-mismo"
	case errors.Is(err, issues.ErrRelation), errors.Is(err, issues.ErrNotFound):
		return "rel-inexistente"
	case errors.Is(err, issues.ErrParentCycle):
		return "rel-ciclo-padre"
	case errors.Is(err, issues.ErrDepth):
		return "rel-profundo"
	case errors.Is(err, issues.ErrBlockCycle):
		return "rel-ciclo-dep"
	case errors.Is(err, issues.ErrOrder):
		return "rel-orden"
	case errors.Is(err, issues.ErrCrossRelation), errors.Is(err, issues.ErrCrossOrg):
		return "rel-otro-inexistente"
	case errors.Is(err, issues.ErrCrossArchived):
		return "rel-otro-archivado"
	case errors.Is(err, issues.ErrCrossLimit):
		return "rel-otro-tope"
	}
	if c := transferErrFlash(err); c != "" {
		return c
	}
	return flashFor(err)
}

// ---------- permisos ----------

type issuePerms struct {
	Comment bool // project.comment
	Triage  bool // project.land
	Admin   bool // project.settings
}

func (s *Server) issuePerms(ctx context.Context, u *store.User, ref ProjectRef) issuePerms {
	return issuePerms{
		Comment: s.can(ctx, u, authz.ProjectComment, ref),
		Triage:  s.can(ctx, u, authz.ProjectLand, ref),
		Admin:   s.can(ctx, u, authz.ProjectSettings, ref),
	}
}

func isAuthor(i issues.Issue, u *store.User) bool {
	return u != nil && i.AuthorID != nil && *i.AuthorID == u.ID
}

// ---------- rutas ----------

// routesIssues registra Issues y Hitos. Se llama antes del comodín del proyecto.
func (s *Server) routesIssues(p *http.ServeMux) {
	s.routesFilters(p)
	b := "/{org}/{proj}/issues"
	p.HandleFunc("GET "+b, s.project(s.issueList))
	p.HandleFunc("GET "+b+"/nuevo", s.project(s.issueNew))
	p.HandleFunc("GET "+b+"/plan", s.project(s.issuePlanNew)) // issues_plan.go
	p.HandleFunc("POST "+b+"/plan", s.project(s.writer(authz.ProjectComment, s.issuePlanSubmit)))
	p.HandleFunc("GET "+b+"/{n}/plan", s.project(s.issuePlanNew)) // partir en tareas uno que ya existe
	p.HandleFunc("POST "+b+"/{n}/plan", s.project(s.writer(authz.ProjectComment, s.issuePlanSubmit)))
	p.HandleFunc("GET "+b+"/parecidos", s.project(s.duplicateIssues))                                 // duplicados.go
	p.HandleFunc("GET "+b+"/csv", s.project(s.issueCSV(newWindowLimiter(csvPerMinute, time.Minute)))) // issues_csv.go
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectComment, s.issueCreate)))
	p.HandleFunc("GET "+b+"/tablero", s.project(s.issueBoard))
	p.HandleFunc("POST "+b+"/-/vista-previa", s.project(s.writer(authz.ProjectComment, s.issueFormPreview)))
	p.HandleFunc("GET /{org}/{proj}/preguntas", s.project(s.questionsPage)) // preguntas.go
	p.HandleFunc("POST /{org}/{proj}/preguntas/{id}", s.project(s.writer(authz.ProjectComment, s.questionAnswer)))
	p.HandleFunc("POST /{org}/{proj}/preguntas/{id}/borrar", s.project(s.writer(authz.ProjectSettings, s.questionErase)))
	s.routesErrands(p)                                                           // recados.go
	p.HandleFunc("GET /{org}/{proj}/notas-agentes", s.project(s.swarmNotesPage)) // notas_enjambre.go
	p.HandleFunc("POST /{org}/{proj}/notas-agentes", s.project(s.writer(authz.ProjectComment, s.swarmNoteCreate)))
	p.HandleFunc("POST /{org}/{proj}/notas-agentes/{id}/fijar", s.project(s.writer(authz.ProjectComment, s.swarmNoteAct("nota-fijada", s.swarmNotePin))))
	p.HandleFunc("POST /{org}/{proj}/notas-agentes/{id}/soltar", s.project(s.writer(authz.ProjectComment, s.swarmNoteAct("nota-suelta", s.swarmNoteUnpin))))
	p.HandleFunc("POST /{org}/{proj}/notas-agentes/{id}/ya-no-vale", s.project(s.writer(authz.ProjectComment, s.swarmNoteAct("nota-retirada", s.swarmNoteRetire))))
	p.HandleFunc("POST /{org}/{proj}/notas-agentes/{id}/borrar", s.project(s.writer(authz.ProjectComment, s.swarmNoteAct("nota-borrada", s.swarmNoteDelete))))
	p.HandleFunc("GET "+b+"/cola", s.project(s.agentQueuePage)) // cola_agentes.go
	p.HandleFunc("POST "+b+"/cola/reparto", s.project(s.writer(authz.ProjectLand, s.agentQueuePause)))
	p.HandleFunc("POST "+b+"/cola/devolver", s.project(s.writer(authz.ProjectLand, s.agentQueueRetry))) // cola_agentes.go
	p.HandleFunc("POST "+b+"/{n}/cola", s.project(s.writer(authz.ProjectLand, s.agentQueueSet)))
	p.HandleFunc("POST "+b+"/{n}/soltar", s.project(s.writer(authz.ProjectComment, s.agentQueueRelease)))
	p.HandleFunc("POST "+b+"/{n}/intentos/{id}/borrar", s.project(s.writer(authz.ProjectSettings, s.agentQueueErase)))
	p.HandleFunc("POST "+b+"/lote", s.project(s.writer(authz.ProjectLand, s.issueBulk)))
	p.HandleFunc("GET "+b+"/{n}", s.project(s.issuePage))
	p.HandleFunc("GET /{org}/{proj}/vivo/issue/{n}", s.project(s.issueLive))
	// Fuera de issues/{n}/…: issues/importar/{id} chocaría con cualquier issues/{n}/algo.
	p.HandleFunc("GET /{org}/{proj}/trabajo/issue/{n}", s.project(s.issueLiveFragment))
	p.HandleFunc("POST "+b+"/{n}/comentarios", s.project(s.writer(authz.ProjectComment, s.issueComment)))
	p.HandleFunc("POST "+b+"/{n}/descripcion", s.project(s.writer(authz.ProjectComment, s.issueDescription)))
	p.HandleFunc("POST "+b+"/{n}/titulo", s.project(s.writer(authz.ProjectComment, s.issueTitle)))
	p.HandleFunc("POST "+b+"/{n}/reaccion", s.project(s.writer(authz.ProjectComment, s.issueReact)))
	p.HandleFunc("POST "+b+"/{n}/suscripcion", s.project(s.writer(authz.ProjectRead, s.issueSubscription)))
	p.HandleFunc("POST "+b+"/{n}/fijar", s.project(s.writer(authz.ProjectLand, s.issuePin)))
	p.HandleFunc("POST "+b+"/{n}/estado", s.project(s.writer(authz.ProjectComment, s.issueState)))
	p.HandleFunc("POST "+b+"/{n}/etiquetas", s.project(s.writer(authz.ProjectLand, s.issueLabel)))
	p.HandleFunc("POST "+b+"/{n}/enlaces", s.project(s.writer(authz.ProjectLand, s.issueLink)))
	p.HandleFunc("POST "+b+"/{n}/asignados", s.project(s.writer(authz.ProjectLand, s.issueAssign)))
	p.HandleFunc("POST "+b+"/{n}/hito", s.project(s.writer(authz.ProjectLand, s.issueMilestone)))
	p.HandleFunc("POST "+b+"/{n}/bloqueo", s.project(s.writer(authz.ProjectLand, s.issueLock)))
	p.HandleFunc("POST "+b+"/{n}/tipo", s.project(s.writer(authz.ProjectLand, s.issueKind)))
	p.HandleFunc("POST "+b+"/{n}/mover", s.project(s.writer(authz.ProjectLand, s.issueMove)))
	p.HandleFunc("POST "+b+"/{n}/padre", s.project(s.writer(authz.ProjectLand, s.issueParent)))
	p.HandleFunc("POST "+b+"/{n}/hijos", s.project(s.writer(authz.ProjectLand, s.issueChildren)))
	p.HandleFunc("POST "+b+"/{n}/casilla", s.project(s.writer(authz.ProjectComment, s.issueTaskConvert)))
	p.HandleFunc("POST "+b+"/{n}/dependencias", s.project(s.writer(authz.ProjectLand, s.issueDeps)))
	p.HandleFunc("POST "+b+"/{n}/transferir", s.project(s.writer(authz.ProjectLand, s.issueTransfer)))
	p.HandleFunc("GET /{org}/{proj}/hitos", s.project(s.milestonesPage))
	p.HandleFunc("GET /{org}/{proj}/hitos/{id}", s.project(s.milestoneDetailPage))
	p.HandleFunc("POST /{org}/{proj}/hitos/{id}/orden", s.project(s.writer(authz.ProjectLand, s.milestoneOrder)))
	p.HandleFunc("POST /{org}/{proj}/hitos", s.project(s.writer(authz.ProjectLand, s.milestoneCreate)))
	p.HandleFunc("POST /{org}/{proj}/hitos/{id}/editar", s.project(s.writer(authz.ProjectLand, s.milestoneEdit)))
	p.HandleFunc("POST /{org}/{proj}/hitos/{id}/estado", s.project(s.writer(authz.ProjectLand, s.milestoneState)))
	p.HandleFunc("POST /{org}/{proj}/hitos/{id}/borrar", s.project(s.writer(authz.ProjectLand, s.milestoneDelete)))
}

// wireIssues crea el servicio y lo conecta al vigilante de jigd (cierra los `fixes` y reabre al revertir).
func (s *Server) wireIssues() {
	s.issues = issues.New(s.pool, s.q, s.conv, s.labels)
	s.issues.CanUserRead = func(ctx context.Context, userID, projectID uuid.UUID) bool {
		u, err := s.q.GetUser(ctx, userID)
		if err != nil {
			return false
		}
		return s.accountCan(ctx, u, authz.ProjectRead, projectID)
	}
	s.conv.CanUserRead = s.issues.CanUserRead
	s.issues.QueueAccess = s.queueAccess
	s.issues.Maintainers = func(ctx context.Context, projectID uuid.UUID) ([]uuid.UUID, error) {
		p, err := s.q.GetProjectByID(ctx, projectID)
		if err != nil {
			return nil, err
		}
		return notify.Maintainers(authz.WithSession(ctx, nil), s.q, s.authz, p)
	}
	s.conv.RespondsFor = s.authz.RespondsFor
	s.conv.Moderators = s.purgeApprovers
	s.conv.LocalModerators = s.purgeLocals
	s.issues.MayCloseFrom = func(ctx context.Context, u store.User, target uuid.UUID) (bool, error) {
		p, err := s.q.ProjectByID(ctx, target)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if err := s.com.AgentReach(ctx, u, p.OrgID); errors.Is(err, community.ErrAgentPrivateOrg) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		d, err := s.authz.Decide(ctx, authz.ActorOf(u), authz.ProjectLand, authz.ProjectRes(p))
		return d.Allowed, err
	}
	s.issues.Jig = s.jd
	s.issues.JigFolders = func(ctx context.Context, projectID uuid.UUID) ([]jigd.Folder, error) {
		p, err := s.q.GetProjectByID(ctx, projectID)
		if err != nil || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
			return nil, err
		}
		f, err := s.jd.Folders(ctx, p.JigdProject)
		return f.Folders, err
	}
	s.issues.OnMilestone = func(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, title string, open bool) {
		s.bridge.MilestoneChanged(ctx, p, actor, id, title, open)
	}
	s.issues.OnQuestion = func(ctx context.Context, p conv.Project, x issues.Question, by uuid.UUID) {
		s.bridge.QuestionChanged(ctx, p, x, by)
	}
	s.issues.OnQueued = func(ctx context.Context, p conv.Project, w issues.QueuedWork) {
		s.bridge.QueuedWork(ctx, p, w)
	}
	s.issues.OnQueueMove = func(ctx context.Context, p conv.Project, m issues.QueueMove) {
		s.bridge.QueueMoved(ctx, p, m)
	}
	s.issues.OnPlanCreated = func(ctx context.Context, p conv.Project, actor conv.Actor, plan issues.Plan) {
		s.bridge.PlanCreated(ctx, p, actor, plan)
	}
	s.issues.OnPlanDone = func(ctx context.Context, p conv.Project, actor conv.Actor, number, total int) {
		s.bridge.PlanCompleted(ctx, p, actor, number, total)
	}
	s.issues.OnExhausted = func(ctx context.Context, p conv.Project, number int, agent string, tries, max int) {
		s.bridge.QueueExhausted(ctx, p, number, agent, tries, max)
	}
	s.issues.OnDrained = func(ctx context.Context, p conv.Project, d issues.QueueDrain) error {
		return s.bridge.QueueDrained(ctx, p, d)
	}
	s.issues.OnBreaker = func(ctx context.Context, p conv.Project, x issues.BreakerStop) {
		// Sin cuenta no hay a quién nombrar, y un aviso sin agente se lee como «todos los del proyecto».
		if x.Account != nil {
			s.bridge.AgentStopped(ctx, p.ID, webhooks.AgentStop{Agent: x.Account, Reason: webhooks.StopReverts, Key: x.At.UTC().Format(time.RFC3339Nano)})
		}
	}
	s.issues.OnOffHours = func(ctx context.Context, p conv.Project, agent uuid.UUID, until time.Time) {
		s.bridge.AgentOffHours(ctx, p.ID, agent, until)
	}
	s.issues.StuckResponders = s.stuckResponders
	s.issues.OnStuck = func(ctx context.Context, p conv.Project, account uuid.UUID, agent string, since time.Time) {
		s.bridge.AgentStuck(ctx, p.ID, account, agent, since)
	}
	s.issues.OnErrandRead = func(ctx context.Context, a issues.ErrandAck) {
		s.bridge.ErrandRead(ctx, a.ProjectID, a.ID, a.Agent, a.Author)
	}
	s.api.SetIssues(api.IssueTools{Issues: s.issues, Conv: s.conv, Labels: s.labels, Tests: s.pruebasDe})
	// El webhook de «issue abierto» se guarda con el issue (notify, reparto): no depende de que la petición llegue al final.
	s.issues.Opening = func(ctx context.Context, p conv.Project, actor conv.Actor, number int, labelIDs []uuid.UUID) error {
		if s.vivo.hub == nil || !s.vivo.hub.Durable() {
			return nil
		}
		_, err := s.vivo.hub.Publish(ctx, s.issueNotice(ctx, p, actor, number, labelIDs))
		return err
	}
	s.issues.OnOpen = func(ctx context.Context, p conv.Project, actor conv.Actor, i issues.Issue) {
		ctx = context.WithoutCancel(ctx)
		s.bridge.Arrived(ctx, p.ID, actor, i.Number)
		if s.vivo.hub == nil || !s.vivo.hub.Durable() {
			s.bridge.OpenedIssue(ctx, p, actor, i.Number, i.Title, i.Kind)
			return
		}
		// El de un issue recién creado ya se guardó (la misma clave no sale dos veces); esto es para el que llega por traslado.
		ids := make([]uuid.UUID, 0, len(i.Labels))
		for _, l := range i.Labels {
			ids = append(ids, l.ID)
		}
		if _, err := s.vivo.hub.Publish(ctx, s.issueNotice(ctx, p, actor, i.Number, ids)); err != nil {
			slog.Warn("webhooks: no se pudo guardar el aviso de issue abierto", "proyecto", p.Slug, "issue", i.Number, "error", err)
		}
	}
	s.issues.Notes = func(ctx context.Context, jigdProject string, tx uint64) string {
		show, err := s.jd.Show(ctx, jigdProject, tx) // sin guardar: aquí solo hay el nombre, que se puede volver a usar
		if err != nil || show.AgentSays.Notes == nil {
			return ""
		}
		return show.AgentSays.Notes.Text
	}
}

// accountCan pregunta a authz por una cuenta que no es la de la petición (avisos, suscripciones y lands).
func (s *Server) accountCan(ctx context.Context, u store.User, act authz.Action, projectID uuid.UUID) bool {
	p, err := s.q.ProjectByID(ctx, projectID)
	return err == nil && s.authz.Can(ctx, authz.ActorOf(u), act, authz.ProjectRes(p))
}

// onVerify lo llama el vigilante cada vez que lee el estado del verificador de un proyecto.
func (s *Server) onVerify(ctx context.Context, p store.Project, v jigd.VerifyFull) {
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("issues: organización del proyecto", "proyecto", p.Slug, "error", err)
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}
	verde := issues.Verde{Pruebas: jigd.QuienPrueba(ctx, v.Status(), nil, runners.TestersOf(s.q), p.ID), Tip: v.Tip}
	if v.Green != nil {
		g := v.Green.Tx
		verde.Green = &g
	}
	if err := s.issues.Reconcile(ctx, p, cp, verde); err != nil {
		slog.Warn("issues: reconciliar con jig", "proyecto", p.Slug, "error", err)
	}
	s.incidentQueue(ctx, p, cp, v) // incidente_cola.go; después de Reconcile: lo que cierra un `fixes` ya está cerrado
	// Con el índice ya al día: a quién le revirtieron demasiado. Si falla se mira en la pasada siguiente.
	if err := s.issues.SweepBreaker(ctx, cp); err != nil {
		slog.Warn("cortacircuitos: pasada", "proyecto", p.Slug, "error", err)
	}
}

// ---------- lista ----------

// IssueListVM es el dato de la lista de issues.
type IssueListVM struct {
	Page
	Unseen      map[int]int                   // comentarios nuevos desde tu última visita, por número
	Refs        map[uuid.UUID]templ.Component // referencias automáticas de cada título, que van a su lado
	Estimates   bool                          // el proyecto estima: se puede ordenar por estimación
	Perms       issuePerms
	Q           issues.Query
	QText       string
	Res         issues.Result
	Labels      []labels.Label
	Milestones  []issues.Milestone
	People      []issues.Candidate
	Types       []issues.Type // tipos de issue; la lista completa solo la ve quien hace triaje
	Unknown     bool          // la búsqueda nombra una etiqueta u hito que no existe
	AnyIssue    bool          // el proyecto tiene issues (aunque este filtro no devuelva ninguno)
	Base        string
	Member      bool // ve la cola de agentes
	OpenTotal   int
	ClosedTot   int
	Working     map[string]bool      // issues con una carpeta trabajándolos ahora (issues.WorkingKey); vacío para un anónimo
	Marked      map[int]bool         // issues que llegan marcados (los que un lote rechazó), para no perder la selección
	Saved       []issues.SavedFilter // los filtros guardados que ve quien mira (filtros.go)
	FiltersBase string
	Report      *BulkReportVM    // qué pasó con cada issue en el último lote de Padre o Bloqueado por
	BulkDo      string           // la acción de ese lote, que vuelve elegida en la barra
	Targets     []TransferTarget // a qué proyectos puede mover varios quien hace triaje

	Prueba jigd.Pruebas // quién prueba lo que entra: qué se dice de `fixes #N`
}

func (s *Server) issuePage0(ctx context.Context, ref ProjectRef, u *store.User, title string, crumbs ...Crumb) (Page, error) {
	pg, err := s.dbPage(ctx, ref, u, "issues", title, append([]Crumb{{Label: "Issues", Href: ref.Base() + "/issues"}}, crumbs...)...)
	if err != nil {
		return pg, err
	}
	return pg, nil
}

func (s *Server) issueList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.issuePage0(ctx, ref, u, "Issues")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Crumbs = pg.Crumbs[:1]
	pg.Crumbs = []Crumb{{Label: ref.Project.Name, Href: ref.Base()}, {Label: "Issues"}}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	q, lq := issueListQuery(r, u)
	p := convProject(ref)
	if q.TooBig {
		pg.Flash, pg.FlashKind = issues.ErrFilterTerms.Error(), "error"
	}
	res, err := s.issues.List(ctx, p, lq)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los issues", err.Error())
		return
	}
	vm := IssueListVM{Page: pg, Perms: s.issuePerms(ctx, u, ref), Q: q, QText: q.String(), Res: res, Base: ref.Base() + "/issues"}
	vm.Prueba = s.pruebasDe(ctx, ref.Project)
	// Sin la escala la lista sigue sirviendo: solo falta ofrecer ese orden.
	scale, err := s.issues.EstimateScale(ctx, ref.Project.ID)
	if err != nil {
		slog.ErrorContext(ctx, "estimaciones: no se pudo leer la escala", "error", err)
	}
	vm.Estimates = scale != ""
	vm.Member = s.isMember(ctx, ref.Project, u)
	if vm.Perms.Triage { // solo quien hace triaje ve la barra de lote y su resultado
		vm.Report, vm.Marked = parseBulkReport(r.URL.Query())
		vm.BulkDo = r.URL.Query().Get("lote")
		vm.Targets = s.transferTargets(ctx, ref, u)
	}
	if vm.Labels, err = s.labels.Effective(ctx, p); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return
	}
	if vm.Milestones, err = s.issues.Milestones(ctx, p); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los hitos", err.Error())
		return
	}
	vm.People, _ = s.issues.Candidates(ctx, p)
	if vm.Perms.Triage {
		if vm.Types, err = s.issues.Types(ctx, p.OrgID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los tipos de issue", err.Error())
			return
		}
	}
	vm.FiltersBase = ref.Base() + "/filtros"
	who := issues.FilterUser{Triage: vm.Perms.Triage}
	if u != nil {
		who.ID, who.Name = u.ID, u.Handle
	}
	if vm.Saved, err = s.issues.Filters(ctx, p, who); err != nil {
		// Sin ellos la lista sigue sirviendo.
		slog.ErrorContext(ctx, "filtros: no se pudieron leer", "error", err)
	}
	vm.Unknown = res.Total == 0 && labelOrMilestoneUnknown(q, vm.Labels, vm.Milestones)
	counts, _ := s.q.CountIssues(ctx, ref.Project.ID)
	for _, c := range counts {
		if c.State == "open" {
			vm.OpenTotal = int(c.N)
		} else {
			vm.ClosedTot = int(c.N)
		}
	}
	vm.AnyIssue = vm.OpenTotal+vm.ClosedTot > 0
	if pg.Status != nil && s.isMember(ctx, ref.Project, u) {
		fs := jigd.Folders{Folders: pg.Status.Folders}
		vm.Working = issues.WorkingSet(func(uuid.UUID) (jigd.Folders, string, bool) { return fs, ref.Project.Slug, true }, res.Items)
	}
	vm.Unseen = s.unseenIn(ctx, ref, u, "issue")
	if rules := s.conv.Autolinks(ctx, ref.Project.ID); len(rules) > 0 {
		vm.Refs = map[uuid.UUID]templ.Component{}
		for _, i := range res.Items {
			vm.Refs[i.ID] = refsBeside(i.Title, rules)
		}
	}
	s.touch(ref)
	s.render(w, r, http.StatusOK, issueListView(vm))
}

func labelOrMilestoneUnknown(q issues.Query, ls []labels.Label, ms []issues.Milestone) bool {
	for _, n := range q.Labels {
		found := false
		for _, l := range ls {
			found = found || strings.EqualFold(l.Name, n)
		}
		if !found {
			return true
		}
	}
	if q.Milestone != "" && q.Milestone != "*" && q.Milestone != "ninguno" {
		for _, m := range ms {
			if strings.EqualFold(m.Title, q.Milestone) {
				return false
			}
		}
		return true
	}
	return false
}

// queryWith devuelve la búsqueda canónica después de cambiar algo (para los enlaces de filtros y orden).
func queryWith(q issues.Query, f func(*issues.Query)) string {
	q.Page = 0
	f(&q)
	return q.String()
}

// hrefWith es el enlace a la lista con un filtro cambiado.
func hrefWith(vm IssueListVM, what, val string) string {
	return issuesHref(vm.Base, queryWith(vm.Q, func(q *issues.Query) {
		switch what {
		case "state":
			q.State = val
		case "label":
			q.Labels = append(append([]string{}, q.Labels...), val)
		case "assignee":
			q.Assignee, q.Assignees, q.AssigneeKind = val, nil, ""
		case "agents":
			q.Assignee, q.Assignees, q.AssigneeKind = "", nil, "agent"
		case "milestone":
			q.Milestone = val
		case "kind":
			q.Kind = val
		case "type":
			q.TypeName = val
		case "sort":
			q.Sort = val
		}
	}))
}

func assigneeOption(p issues.Candidate) string {
	if p.Kind == "agent" {
		return p.Name + " (agente)"
	}
	return p.Name
}

func iconosURL() string { return static.URL("iconos.svg") }

// islandVersion cambia en cada pintado: el morph de htmx no toca una isla montada cuyo data-src sea el mismo, así que sin esto
// cambiar de vista o filtrar un tablero dejaba en pantalla las tarjetas anteriores.
func islandVersion() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }

func issuesHref(base string, q string) string {
	return base + "?q=" + url.QueryEscape(q)
}

// ---------- abrir un issue ----------

// IssueNewVM es el dato del formulario de un issue nuevo.
type IssueNewVM struct {
	Page
	Perms      issuePerms
	Templates  []issues.Template
	Blank      bool                 // se ofrece «Issue en blanco» (el proyecto no lo desactivó en config.yml)
	Links      []issues.ContactLink // enlaces de contacto de config.yml
	Warnings   []issues.Warning     // archivos de plantilla que no valen; solo los ve quien mantiene el proyecto
	Chosen     *issues.Template
	Title      string
	TitleError string
	Body       string
	Answers    issues.Answers    // plantilla con formulario: lo escrito en cada campo, por id
	Errors     map[string]string // errores por id de campo; la clave "" es de todo el formulario
	Info       map[int]string    // HTML de los textos informativos del formulario, por posición del campo
	Labels     []labels.Label
	Picked     map[uuid.UUID]bool
	Milestones []issues.Milestone
	People     []issues.Candidate
	From       string // comentario del que parte: viaja por el selector de plantillas en lugar de su cita
	CopyOf     int    // issue que se copia (`?copia=`): también viaja en lugar de su texto
	Assignee   string // asignado preseleccionado
	Milestone  string // hito preseleccionado
	Types      []issues.Type
	TypeName   string // tipo preseleccionado
	Base       string
	Contrib    ContribLinks // lo que pide el proyecto a quien abre un issue
	Welcome    *Welcome     // el saludo del proyecto, si es la primera vez
}

func (s *Server) catalogFor(ctx context.Context, ref ProjectRef) issues.Catalog {
	cat, err := issues.LoadCatalog(ctx, s.jd, ref.Project)
	if err != nil {
		return issues.DefaultCatalog()
	}
	return cat
}

// newDraft es lo que ya hay en la página de un issue nuevo: viene de la dirección (primera visita) o de un envío que
// no pasó (Redo), y entonces se conserva todo lo escrito.
type newDraft struct {
	Slug, Title, Body   string
	TitleError          string
	Answers             issues.Answers
	Errors              map[string]string
	Redo                bool
	Labels              map[uuid.UUID]bool
	Assignee, Milestone string
	TypeName            string
	From                string             // el comentario del que parte (`?desde=`); Body trae su cita
	Copy                *issues.CopySource // el issue que se copia (`?copia=`); Title y Body ya traen lo suyo
	CopyOf              int
}

func (s *Server) newIssueVM(ctx context.Context, ref ProjectRef, u *store.User, perms issuePerms, d newDraft) (IssueNewVM, error) {
	pg, err := s.issuePage0(ctx, ref, u, "Nuevo issue", Crumb{Label: "Nuevo"})
	if err != nil {
		return IssueNewVM{}, err
	}
	p := convProject(ref)
	cat := s.catalogFor(ctx, ref)
	vm := IssueNewVM{Page: pg, Perms: perms, Templates: cat.Templates, Blank: cat.BlankEnabled, Links: cat.Links, Base: ref.Base() + "/issues",
		Picked: map[uuid.UUID]bool{}, Title: strings.TrimSpace(d.Title), Body: d.Body, TitleError: d.TitleError, Answers: d.Answers, Errors: d.Errors,
		Assignee: d.Assignee, Milestone: d.Milestone, TypeName: d.TypeName, From: d.From, CopyOf: d.CopyOf, Contrib: s.contribLinks(ctx, ref, u),
		Welcome: s.welcomeFor(ctx, ref, u, "", "", false)}
	if perms.Triage {
		vm.Warnings = cat.Warnings
	}
	if d.Slug == "" && (d.From != "" || d.Copy != nil) && cat.BlankEnabled {
		d.Slug = "-" // desde un comentario o copiando un issue se va directo al formulario
	}
	switch d.Slug {
	case "":
	case "-":
		if cat.BlankEnabled {
			b := issues.Blank()
			vm.Chosen = &b
		}
	default:
		if t, ok := issues.FindTemplate(vm.Templates, d.Slug); ok {
			vm.Chosen = &t
		}
	}
	if vm.Chosen == nil {
		return vm, nil
	}
	if vm.Title == "" && !d.Redo {
		vm.Title = vm.Chosen.Title
	}
	if vm.Body == "" && !d.Redo {
		vm.Body = vm.Chosen.Body
	} else if d.From != "" && vm.Chosen.Body != "" {
		vm.Body += "\n" + vm.Chosen.Body // la cita no desplaza lo que pide la plantilla
	}
	// La primera vez se pintan los valores iniciales del formulario; tras un envío que no pasó, solo lo que se escribió. Un
	// formulario no tiene cuerpo: la cita va delante en su primer campo de texto largo.
	if vm.Chosen.Form && !d.Redo {
		vm.Answers = vm.Chosen.InitialAnswers()
		if d.From != "" || d.Copy != nil { // lo citado o lo copiado va en el primer texto largo
			for _, f := range vm.Chosen.Fields {
				if f.Type != issues.FieldTextarea {
					continue
				}
				quote := d.Body
				if f.Value != "" {
					quote += "\n" + f.Value
				}
				vm.Answers[f.ID] = []string{quote}
				break
			}
		}
	}
	if vm.Chosen.Form {
		vm.Info = map[int]string{}
		for i, f := range vm.Chosen.Fields {
			if f.Type == issues.FieldMarkdown {
				vm.Info[i] = s.conv.RenderMarkdown(ctx, p, f.Text)
			}
		}
	}
	vm.Labels, _ = s.labels.Effective(ctx, p)
	for _, id := range vm.Chosen.LabelIDs(vm.Labels) {
		vm.Picked[id] = true
	}
	vm.Milestones, _ = s.issues.Milestones(ctx, p)
	if perms.Triage {
		vm.Types, _ = s.issues.Types(ctx, p.OrgID)
		if !d.Redo {
			vm.TypeName = vm.Chosen.Type
		}
		vm.People, _ = s.issues.Candidates(ctx, p)
		if d.Redo {
			vm.Picked = d.Labels
		} else if names := s.issues.CurrentAssignees(ctx, *vm.Chosen).AssigneesAmong(vm.People); len(names) > 0 {
			vm.Assignee = names[0]
		}
	}
	// Al copiar, lo del original manda sobre lo de la plantilla.
	if c := d.Copy; c != nil && !d.Redo {
		for _, id := range c.LabelIDs {
			vm.Picked[id] = true
		}
		if c.MilestoneID != nil {
			vm.Milestone = c.MilestoneID.String()
		}
		if perms.Triage {
			vm.TypeName = c.TypeName
			if len(c.Assignees) > 0 {
				vm.Assignee = c.Assignees[0]
			}
		}
	}
	return vm, nil
}

func (s *Server) issueNew(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	perms := s.issuePerms(ctx, u, ref)
	if !perms.Comment {
		s.deny(w, r, ref)
		return
	}
	q := r.URL.Query()
	d := newDraft{Slug: q.Get("plantilla"), Title: q.Get("titulo"), Body: q.Get("cuerpo")}
	if id := q.Get("desde"); id != "" {
		body, ok := s.issueFromComment(r, ref, id)
		if !ok {
			s.notFound(w, r)
			return
		}
		d.Body, d.From = body, id
	} else if n, err := strconv.Atoi(q.Get("copia")); err == nil && n > 0 {
		src, err := s.issues.CopyOf(ctx, convProject(ref), n)
		if errors.Is(err, issues.ErrNotFound) {
			s.notFound(w, r)
			return
		} else if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el issue", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
		d.Title, d.Body, d.Copy, d.CopyOf = firstNonEmpty(d.Title, src.Title), src.Body, &src, n
	}
	vm, err := s.newIssueVM(ctx, ref, u, perms, d)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, issueNewView(vm))
}

// issueNewAgain vuelve a pintar el formulario tras un envío que no pasó, con todo lo escrito y los errores junto a su campo.
func (s *Server) issueNewAgain(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, perms issuePerms, d newDraft, flash string) {
	d.Redo = true
	vm, err := s.newIssueVM(r.Context(), ref, &u, perms, d)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if f, ok := flashTexts[flash]; ok {
		vm.FlashKind, vm.Flash = f[0], f[1]
	}
	s.render(w, r, http.StatusUnprocessableEntity, issueNewView(vm))
}

func (s *Server) issueCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	perms := s.issuePerms(ctx, &u, ref)
	cat := s.catalogFor(ctx, ref)
	slug := r.FormValue("plantilla")
	var tpl *issues.Template
	if slug != "" && slug != "-" {
		if t, ok := issues.FindTemplate(cat.Templates, slug); ok {
			tpl = &t
		}
	}
	if tpl == nil && !cat.BlankEnabled {
		s.setFlash(w, "issue-sin-plantilla")
		http.Redirect(w, r, ref.Base()+"/issues/nuevo", http.StatusSeeOther)
		return
	}
	// Llegan respuestas de una plantilla que ya no está (o jigd no respondió y quedan las de fábrica): abrir «en blanco» las
	// tiraría. Un 503 no repinta la página, así que lo escrito sigue ahí para reintentar.
	if tpl == nil {
		for k := range r.PostForm {
			if strings.HasPrefix(k, "campo_") {
				s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer la plantilla", "No se abrió el issue. Vuelve atrás: lo que escribiste sigue en el formulario.")
				return
			}
		}
	}
	in := issues.CreateInput{Title: r.FormValue("titulo"), Body: r.FormValue("body"), Kind: r.FormValue("tipo")}
	p := convProject(ref)
	draft := newDraft{Slug: firstNonEmpty(slug, "-"), Title: in.Title, Body: in.Body, Labels: map[uuid.UUID]bool{},
		Assignee: r.FormValue("asignado"), Milestone: r.FormValue("hito"), TypeName: r.FormValue("tipo_issue")}
	// Con formulario, la descripción se compone de las respuestas; si algo no vale, vuelve la misma página con lo escrito.
	if tpl != nil && tpl.Form {
		draft.Answers = postedAnswers(*tpl, r.Form)
		body, errs := tpl.Compose(draft.Answers)
		if strings.TrimSpace(in.Title) == "" {
			draft.TitleError = "Escribe un título."
		}
		if len(errs) > 0 || draft.TitleError != "" {
			draft.Errors = errs
			for _, v := range r.Form["etiqueta"] {
				if id, err := uuid.Parse(v); err == nil {
					draft.Labels[id] = true
				}
			}
			s.issueNewAgain(w, r, ref, u, perms, draft, "")
			return
		}
		in.Body = body
	}
	// Las etiquetas y los asignados de la plantilla los pone quien abre (los escribió quien mantiene el proyecto); el
	// resto (etiquetas a mano, asignados a mano, hito) es de triaje y, si lo hace, manda su elección.
	if tpl != nil {
		if in.Kind == "" {
			in.Kind = tpl.Kind
		}
		all, _ := s.labels.Effective(ctx, p)
		in.LabelIDs = tpl.LabelIDs(all)
		if len(tpl.Assignees) > 0 {
			people, _ := s.issues.Candidates(ctx, p)
			in.Assignees = s.issues.CurrentAssignees(ctx, *tpl).AssigneesAmong(people)
		}
	}
	if perms.Triage {
		in.LabelIDs, in.Assignees = in.LabelIDs[:0], nil
		all, err := s.labels.Effective(ctx, p)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
			return
		}
		// Una etiqueta borrada mientras se escribía se deja fuera: Create las pone después de abrir el issue y fallaría a medias.
		for _, v := range r.Form["etiqueta"] {
			if id, err := uuid.Parse(v); err == nil && slices.ContainsFunc(all, func(l labels.Label) bool { return l.ID == id }) {
				in.LabelIDs = append(in.LabelIDs, id)
				draft.Labels[id] = true
			}
		}
		for _, a := range r.Form["asignado"] {
			if strings.TrimSpace(a) != "" {
				in.Assignees = append(in.Assignees, a)
			}
		}
		if id, err := uuid.Parse(r.FormValue("hito")); err == nil {
			in.MilestoneID = &id
		}
	}
	if err := s.issues.CheckAssignees(ctx, p, in.Assignees); err != nil {
		s.issueNewAgain(w, r, ref, u, perms, draft, issueFlash(err))
		return
	}
	// El tipo: el que fija la plantilla y, con triaje, el que se eligió. Uno que la organización no tiene (o que se borró
	// mientras se escribía) se deja fuera.
	typeName := ""
	if tpl != nil {
		typeName = tpl.Type
	}
	if perms.Triage && r.PostForm.Has("tipo_issue") {
		typeName = r.PostFormValue("tipo_issue")
	}
	if typeName != "" {
		t, err := s.issues.TypeByName(ctx, p.OrgID, typeName)
		if err == nil {
			in.TypeID = &t.ID
		} else if !errors.Is(err, issues.ErrType) {
			s.logErr(r, err)
			s.issueNewAgain(w, r, ref, u, perms, draft, "issue-fallo")
			return
		}
	}
	i, err := s.issues.Create(ctx, p, convActor(u), in)
	if err != nil {
		if s.overLimit(w, r, err) {
			return
		}
		switch {
		case errors.Is(err, issues.ErrTitle):
			draft.TitleError = "El título debe tener entre 1 y 200 caracteres."
			s.issueNewAgain(w, r, ref, u, perms, draft, "")
		case errors.Is(err, issues.ErrAssignee), errors.Is(err, issues.ErrMilestone), errors.Is(err, conv.ErrTooLong):
			s.issueNewAgain(w, r, ref, u, perms, draft, issueFlash(err))
		default:
			code := issueFlash(err)
			if code == "no-guardado" {
				s.logErr(r, err)
				code = "issue-fallo"
			}
			s.issueNewAgain(w, r, ref, u, perms, draft, code)
		}
		return
	}
	s.setFlash(w, "issue-creado")
	http.Redirect(w, r, issueBase(ref, i.Number), http.StatusSeeOther)
}

// ---------- detalle ----------

// IssueVM es el dato de la página de un issue. Reutiliza ChangeVM para la conversación, las etiquetas y los enlaces.
type IssueVM struct {
	ChangeVM
	Welcome     *Welcome // a quien abrió este issue, si es lo primero que hace en el proyecto
	Issue       issues.Issue
	Perms       issuePerms
	CanEdit     bool   // título y descripción: triaje, o quien lo abrió si D36 le deja
	CanClose    bool   // el botón de cerrar o reabrir: igual; D36 solo limita reabrir
	AuthorNote  string // a quien lo abrió, por qué no puede reescribirlo o reabrirlo (D36)
	CanSplit    bool   // «Partir en tareas» (issues_plan.go)
	NoReturn    bool   // quien lo abrió puede cerrarlo, pero no podrá reabrirlo: se le dice antes
	NeedsReason bool   // quien lo abrió lo reabre solo diciendo qué sigue fallando (lo cerró un cambio)
	CanComment  bool   // false en un issue bloqueado sin triaje
	// CanPurgeTitles: puede eliminar títulos anteriores (borrado.go).
	CanPurgeTitles bool
	Salida         *Salida // cerrado por un cambio de este proyecto: en qué versión y entornos está ya
	Lands          []issues.LandLink
	VerifyMode     string // modo del verificador ("" si no hay); solo se lee cuando un land espera @verde
	EstimateScale  string // escala de estimación del proyecto; vacía si no estima
	Live           IssueLiveVM
	People         []issues.Candidate
	Estados        map[string]StatusVM // de los asignados y de a quién se puede asignar, lo que quien mira ve
	Milestones     []issues.Milestone
	Types          []issues.Type // solo con triaje
	Duplicates     []issues.Issue
	Next           string
	Rel            issues.Relations    // padre, hijos y dependencias
	Cross          issues.CrossList    // dependencias con otros proyectos que quien mira puede leer (issues_cross.go)
	CrossManage    map[uuid.UUID]bool  // en cuáles de esos proyectos puede quitarlas
	Tree           issues.Tree         // los sub-issues de todos los niveles
	Plan           issues.PlanProgress // en qué van los hijos directos de este proyecto
	Cost           *issues.Cost        // cuánto costó; solo para miembros (coste.go)
	Boards         []IssueBoardLink    // tableros donde está y que quien mira puede leer
	Sub            issues.Subscription // si quien mira sigue el issue o lo silenció (solo con cuenta)
	ToDisc         IssueToDiscVM       // convertirlo en discusión, o en cuál se convirtió (convertir_discusion.go)
	// Transfer es de dónde vino y a dónde fue el issue si se transfirió; Targets, los proyectos a los que quien tiene triaje puede
	// transferirlo (vacío: no hay a dónde).
	Transfer issues.TransferInfo
	Targets  []TransferTarget
	Queue    issueQueueState // la cola de agentes; solo con triaje
	Claim    *ClaimBoxVM     // quién dijo «me encargo» (apartar.go); nil si no hay nada que enseñar
	Original bool            // se pidió el original de un issue transferido (?original), no la redirección

	// Espera dice, para cada proyecto con un `fixes` que espera @verde, cómo están sus pruebas ahora (clave: LandLink.Project;
	// vacía, el propio). Un proyecto que quien mira no puede leer no se consulta.
	Espera map[string]esperaPruebas
	// CanLinkName: quien mira puede vincular nombres de jig a cuentas (administra la organización).
	CanLinkName bool
	// Linked son los autores importados que confirmaron desde su cuenta quiénes son aquí (solo en un issue importado).
	Linked []issueload.Link
}

// cuentaVinculadaDespues es un `fixes` que entró sin cuenta y cuyo nombre se vinculó más tarde.
const cuentaVinculadaDespues = "sin_cuenta_al_entrar"

func (s *Server) loadIssue(ctx context.Context, ref ProjectRef, u *store.User, n int, req conv.PageRequest) (IssueVM, error) {
	var vm IssueVM
	p := convProject(ref)
	i, err := s.issues.Load(ctx, p, n)
	if err != nil {
		return vm, err
	}
	vm.Issue = i
	if vm.EstimateScale, err = s.issues.EstimateScale(ctx, p.ID); err != nil {
		return vm, err
	}
	if !i.Open() && i.ClosedByTx > 0 && i.ClosedByProjectID == uuid.Nil {
		vm.Salida = s.salidaDe(ctx, ref, u, i.ClosedByTx)
	}
	vm.Autolinks = s.conv.Autolinks(ctx, ref.Project.ID)
	vm.Perms = s.issuePerms(ctx, u, ref)
	var rights issues.Rights
	if u != nil {
		if rights, err = s.issues.RightsOf(ctx, p, i, convActor(*u), vm.Perms.Triage); err != nil {
			return vm, err
		}
	}
	own := isAuthor(i, u) && vm.Perms.Comment
	vm.CanEdit = vm.Perms.Triage || (own && rights.Rewrite == nil)
	vm.CanSplit = u != nil && vm.Perms.Comment && vm.Perms.Triage && i.Open() && s.catalogFor(ctx, ref).BlankEnabled
	vm.CanClose = vm.Perms.Triage || (own && (i.Open() || rights.Reopen == nil))
	if errors.Is(rights.Reopen, issues.ErrConverted) { // convertido en discusión: tampoco con triaje
		vm.CanClose = false
	}
	if own && !vm.Perms.Triage {
		vm.NoReturn = i.Open() && errors.Is(rights.Rewrite, issues.ErrAuthorLocked)
		vm.NeedsReason = !i.Open() && rights.Reopen == nil && rights.NeedsReason
		why := rights.Rewrite
		if !i.Open() && rights.Reopen != nil {
			why = rights.Reopen
		}
		if why != nil {
			vm.AuthorNote = flashTexts[issueFlash(why)][1]
		}
	}
	vm.CanComment = vm.Perms.Comment && (!i.Locked || vm.Perms.Triage)
	vm.Claim = s.claimBox(ctx, ref, u, i)
	sub := issues.Subject(p, n)
	x := ChangeConv{CanComment: vm.CanComment, CanWrite: vm.Perms.Triage, CanSettings: vm.Perms.Admin, Emojis: conv.Emojis}
	viewer := s.viewerOf(ctx, ref, u, vm.Perms.Admin)
	viewer.FixedDescription = rights.Rewrite != nil // sin casillas que marcar en una descripción que no puede reescribir
	viewer.FixedComments = rights.EditComments != nil
	// Las casillas enlazadas a un sub-issue se pintan según su estado, y se ofrece convertir las demás a quien puede abrir issues
	// y reescribir la descripción (issues_casilla.go).
	if vm.Rel, err = s.issues.Relations(ctx, p, n); err != nil {
		return vm, err
	}
	if vm.Cross, err = s.issues.Cross(ctx, p, n); err != nil {
		return vm, err
	}
	if vm.Perms.Triage {
		vm.CrossManage = s.crossManage(ctx, ref, u, vm.Cross)
	}
	if vm.Issue.SubTotal > 0 {
		if vm.Tree, err = s.issues.Tree(ctx, p, n); err != nil {
			return vm, err
		}
		if vm.Plan, err = s.issues.Progress(ctx, p, n, s.isMember(ctx, ref.Project, u)); err != nil {
			return vm, err
		}
	}
	for _, c := range vm.Rel.Children {
		viewer.SubTasks = append(viewer.SubTasks, md.SubTask{N: uint64(c.Number), Closed: !c.Open()})
	}
	if vm.CanEdit && vm.Perms.Comment && (vm.Perms.Triage || s.catalogFor(ctx, ref).BlankEnabled) {
		viewer.ConvertTask = issueBase(ref, n) + "/casilla"
	}
	if x.Conv, err = s.conv.LoadPage(ctx, sub, viewer, req); err != nil {
		return vm, err
	}
	x.Relaciones = s.relaciones(ctx, ref, u, sub, x.Conv, i.AuthorID)
	if u != nil && i.AuthorID != nil && *i.AuthorID == u.ID {
		vm.Welcome = s.welcomeFor(ctx, ref, u, sub.Kind, sub.Key, true)
	}
	x.Labels = i.Labels
	all, err := s.labels.Effective(ctx, p)
	if err != nil {
		return vm, err
	}
	have := map[uuid.UUID]bool{}
	for _, l := range i.Labels {
		have[l.ID] = true
	}
	for _, l := range all {
		if !have[l.ID] {
			x.Available = append(x.Available, l)
		}
	}
	if x.Links, err = s.conv.Links(ctx, sub); err != nil {
		return vm, err
	}
	s.titleLinks(ctx, p.ID, x.Links)
	s.issues.Redact(ctx, p, x.Conv.Entries) // lo de otros proyectos que quien mira no puede leer
	before, err := s.issues.DroppedRelations(ctx, p, n)
	if err != nil {
		return vm, err
	}
	x.Conv.Entries = withRelationHistory(x.Conv.Entries, before)
	// Solo se pregunta si hay un título anterior a la vista: la mayoría de los issues no cambió nunca de título.
	_, token := ctxActor(ctx)
	if !token && u != nil && u.Kind != "agent" && slices.ContainsFunc(x.Conv.Entries, func(e conv.Entry) bool {
		return e.Event != nil && e.Event.Kind == "renamed" && str(e.Event.Data["from"]) != ""
	}) {
		who := conv.Purger{UserID: u.ID, Name: u.Handle, Moderator: s.canModerate(ctx, u, ref)}
		if vm.CanPurgeTitles, err = s.issues.CanPurgeTitles(ctx, p, n, who); err != nil {
			return vm, err
		}
	}
	vm.X = x
	vm.Base = issueBase(ref, n)
	vm.Tab = "issue"
	vm.AgentSummary = s.summaryVM(ctx, ref, u, sub, vm.Base, x.Conv)
	vm.Unseen = s.visit(ctx, u, sub, &vm.X.Conv)
	s.pinned(ctx, ref, u, sub, &vm.ChangeVM, vm.Base)
	vm.Participants = s.participants(ctx, sub)
	vm.Reminder = s.reminderVM(ctx, ref, u, sub, vm.Base)
	if vm.Lands, err = s.issues.Lands(ctx, p, n); err != nil {
		return vm, err
	}
	if s.isMember(ctx, ref.Project, u) {
		cost, err := s.issues.Cost(ctx, p, n)
		if err != nil {
			return vm, err
		}
		vm.Cost = &cost
	}
	motives := make([]motiveIn, len(vm.Lands))
	for k := range vm.Lands {
		motives[k] = motiveIn{vm.Lands[k].ProjectID, &vm.Lands[k].Motive}
	}
	s.titleMotivesIn(ctx, motives)
	if vm.Transfer, err = s.issues.TransferInfoOf(ctx, p, n); err != nil {
		return vm, err
	}
	if vm.ToDisc, err = s.issueToDiscVM(ctx, ref, u, i, vm.Transfer.To != nil); err != nil {
		return vm, err
	}
	vm.Live = s.liveOfIssue(ctx, ref, u, i, vm.Lands)
	for k, l := range vm.Lands {
		if l.NotClosed != issues.SinCuenta || !i.Open() || l.Hidden {
			continue
		}
		if c, err := autoria.DeCambio(ctx, s.q, l.ProjectID, l.Tx); err == nil && (c.Autor != nil || c.Unio != nil) {
			vm.Lands[k].NotClosed = cuentaVinculadaDespues
		} else if u != nil && u.Kind != "agent" {
			role, err := s.authz.OrgRole(ctx, actorOf(u), ref.Project.OrgID)
			vm.CanLinkName = err == nil && role == authz.RoleOwner
		}
	}
	for _, l := range vm.Lands {
		if l.Rel != "fixes" || l.State != "pending" || !i.Open() || l.Hidden || !issues.EsperaVerde(l.CloseWhen) {
			continue
		}
		if _, ok := vm.Espera[l.Project]; ok {
			continue
		}
		if vm.Espera == nil {
			vm.Espera = map[string]esperaPruebas{}
		}
		e := s.esperaDeLand(ctx, ref, l.Project)
		if !s.veMaquina(ctx, ref, u, l, vm.Perms.Triage || vm.CanClose) {
			e.Vista = time.Time{}
		}
		vm.Espera[l.Project] = e
		if l.Project == "" {
			if v, verr := s.verifyFor(ctx, ref.Project); verr == nil {
				vm.VerifyMode = v.Mode
			}
		}
	}
	if u != nil {
		if vm.Sub, err = s.issues.SubscriptionOf(ctx, p, n, u.ID); err != nil {
			return vm, err
		}
	}
	if vm.Perms.Triage {
		if vm.Types, err = s.issues.Types(ctx, p.OrgID); err != nil {
			return vm, err
		}
		// Los intentos primero: leerlos devuelve a la cola lo caducado, y el estado sale ya al día.
		if vm.Queue.History, err = s.issues.Attempts(ctx, p, n); err != nil {
			return vm, err
		}
		if vm.Queue.Reverted, vm.Queue.RevertedTotal, err = s.issues.Reverted(ctx, p, n); err != nil {
			return vm, err
		}
		if vm.Queue.QueueState, err = s.issues.Queued(ctx, i.ID); err != nil {
			return vm, err
		}
		if vm.Queue.Cap, err = s.issues.QueueCapOf(ctx, i.ID); err != nil {
			return vm, err
		}
		vm.People, _ = s.issues.Candidates(ctx, p)
		vm.Milestones, _ = s.issues.Milestones(ctx, p)
		if vm.Transfer.To == nil {
			vm.Targets = s.transferTargets(ctx, ref, u)
		}
	}
	names := make([]string, 0, len(vm.Issue.Assignees)+len(vm.People))
	for _, a := range vm.Issue.Assignees {
		if a.UserID != nil { // un agente sin cuenta no lleva el estado de quien se llame igual
			names = append(names, a.Name)
		}
	}
	for _, c := range vm.People {
		if c.Account {
			names = append(names, c.Name)
		}
	}
	vm.Estados = s.conEstados(ctx, u, vm.Estados, names)
	return vm, nil
}

func (s *Server) issuePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	// Un issue transferido tiene redirección permanente a donde está hoy, salvo que se pida el original (`?original`) o quien mira
	// no pueda leer el destino.
	_, original := r.URL.Query()["original"]
	if !original {
		if mv, moved, err := s.issues.MovedTo(ctx, ref.Project.ID, n); err == nil && moved && conv.CanRead(ctx, ref.Project.ID, mv.ToProjectID) {
			http.Redirect(w, r, "/"+ref.Org.Slug+"/"+mv.ToProject+"/issues/"+strconv.Itoa(mv.ToNumber), http.StatusPermanentRedirect)
			return
		}
	}
	vm, err := s.loadIssue(ctx, ref, u, n, convRequest(r))
	if errors.Is(err, issues.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "Ese issue no existe", "El número #"+strconv.Itoa(n)+" no es un issue de este proyecto (puede ser una propuesta, o no existir todavía).")
		return
	} else if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el issue", err.Error())
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, "#"+strconv.Itoa(n)+" "+vm.Issue.Title, Crumb{Label: "#" + strconv.Itoa(n)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	pg.Meta = s.metaIssue(ref, u, vm) // al compartir el enlace (seo_compartir.go)
	vm.Page = pg
	vm.Proj = &ref
	vm.Original = original
	vm.Boards = s.issueBoardLinks(ctx, ref, u, n)
	// El vínculo de un nombre vale para lo que trajo el archivo: en un issue que llegó transferido, los nombres «importado:» son
	// los de otro proyecto y pueden ser de otra persona.
	if names := importedAuthors(vm); vm.Transfer.From == nil && len(names) > 0 {
		links, err := s.IssueLoads().Links(ctx, ref.Project)
		if err != nil {
			s.logErr(r, err) // sin ellos el issue se lee igual
		}
		for _, l := range links {
			if l.Confirmed && names[l.Name] {
				vm.Linked = append(vm.Linked, l)
			}
		}
	}
	s.touch(ref)
	s.render(w, r, http.StatusOK, issuePageView(vm))
}

// importedAuthors son los nombres «importado:» que firman el issue o alguno de sus comentarios.
func importedAuthors(vm IssueVM) map[string]bool {
	names := map[string]bool{}
	add := func(a conv.Author) {
		if a.ID == nil && strings.HasPrefix(a.Name, issueload.Prefix) {
			names[a.Name] = true
		}
	}
	add(vm.Issue.Author)
	for _, e := range vm.X.Conv.Entries {
		if e.Thread == nil {
			continue
		}
		add(e.Thread.Root.Author)
		for _, c := range e.Thread.Replies {
			add(c.Author)
		}
	}
	return names
}

// issueOf carga el issue de la ruta o responde 404.
func (s *Server) issueOf(w http.ResponseWriter, r *http.Request, ref ProjectRef) (issues.Issue, bool) {
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return issues.Issue{}, false
	}
	i, err := s.issues.Get(r.Context(), convProject(ref), n)
	if err != nil {
		s.notFound(w, r)
		return issues.Issue{}, false
	}
	return i, true
}

func (s *Server) issueBack(w http.ResponseWriter, r *http.Request, ref ProjectRef, i issues.Issue, err error, ok, anchor string) {
	if s.overLimit(w, r, err) {
		return
	}
	code := ok
	if err != nil {
		code = issueFlash(err)
		if code == "no-guardado" {
			s.logErr(r, err)
		}
	}
	if r.FormValue("volver") == "" {
		r.Form.Set("volver", issueBase(ref, i.Number))
	}
	s.done(w, r, ref, code, anchor)
}

func (s *Server) issueComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	perms := s.issuePerms(ctx, &u, ref)
	if i.Locked && !perms.Triage {
		s.issueBack(w, r, ref, i, issues.ErrLocked, "", "conversacion")
		return
	}
	in := s.parseComment(r)
	ci := conv.CommentInput{Body: in.Body}
	body := strings.TrimSpace(in.Body)
	action := r.FormValue("accion")
	if body == "" && (action == "cerrar" || action == "reabrir") {
		// Cerrar o reabrir sin comentario es válido.
	} else {
		if in.Thread != "" {
			id, err := uuid.Parse(in.Thread)
			if err != nil {
				s.issueBack(w, r, ref, i, conv.ErrBadThread, "", "conversacion")
				return
			}
			ci.ThreadID = &id
		}
		c, err := s.conv.AddComment(ctx, issueSubject(ref, i.Number), convActor(u), ci)
		if err != nil {
			s.issueBack(w, r, ref, i, err, "", "conversacion")
			return
		}
		_ = s.issues.Touch(ctx, convProject(ref), i.Number)
		if action == "" {
			s.issueBack(w, r, ref, i, nil, "", "c-"+c.ID.String())
			return
		}
	}
	var err error
	code := ""
	if (perms.Triage || isAuthor(i, &u)) && action == "cerrar" {
		code = s.closeWarn(ctx, ref, i)
		err = s.issues.Close(ctx, convProject(ref), i.Number, convActor(u), closeReason(r), dupOf(r))
		if code == "issue-cerrado" {
			code = ""
		}
	} else if (perms.Triage || isAuthor(i, &u)) && action == "reabrir" {
		err = s.reopenIssue(ctx, ref, u, i, body != "")
	}
	s.issueBack(w, r, ref, i, err, code, "conversacion")
}

func closeReason(r *http.Request) string {
	switch r.FormValue("motivo") {
	case "no-se-hara", "not_planned":
		return issues.NotPlanned
	case "duplicado", "duplicate":
		return issues.Duplicate
	}
	return issues.Resolved
}

func dupOf(r *http.Request) int {
	v := issues.ParseNumbers([]string{r.FormValue("duplicado")})
	if len(v) > 0 {
		return v[0]
	}
	return 0
}

func (s *Server) issueDescription(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	if !isAuthor(i, &u) && !s.can(r.Context(), &u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	rights, err := s.issueRights(r.Context(), ref, u, i)
	if err == nil {
		err = rights.Rewrite
	}
	if err == nil {
		triage := s.can(r.Context(), &u, authz.ProjectLand, ref)
		ctx := conv.WithGuard(descriptionBase(r), s.issues.TextGuard(convProject(ref), i.Number, convActor(u), triage, false))
		err = s.conv.SetDescription(ctx, issueSubject(ref, i.Number), convActor(u), r.FormValue("body"))
	}
	if s.staleDescription(w, r, err) {
		return
	}
	if err == nil {
		_ = s.issues.Touch(r.Context(), convProject(ref), i.Number)
	}
	s.issueBack(w, r, ref, i, err, "descrito", "descripcion")
}

func (s *Server) issueTitle(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	if !isAuthor(i, &u) && !s.can(r.Context(), &u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	triage := s.can(r.Context(), &u, authz.ProjectLand, ref)
	err := s.issues.SetTitleAs(r.Context(), convProject(ref), i.Number, convActor(u), triage, r.FormValue("titulo"))
	s.issueBack(w, r, ref, i, err, "guardado", "")
}

func (s *Server) issueReact(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	id, err := s.conv.EnsureDescriptionID(r.Context(), issueSubject(ref, i.Number))
	if err == nil {
		_, err = s.conv.ToggleReaction(s.triageCtx(r.Context(), ref, u, "issue"), id, u.ID, r.FormValue("emoji"))
	}
	s.issueBack(w, r, ref, i, err, "", "descripcion")
}

// issueSubscription: «Suscribirme», «cada comentario» y «Silenciar» de la ficha. Campo: accion = suscribir | todo | silenciar | quitar.
func (s *Server) issueSubscription(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	ctx, p := r.Context(), convProject(ref)
	var err error
	code := "issue-suscrito"
	switch r.FormValue("accion") {
	case "silenciar":
		err = s.issues.Mute(ctx, p, i.Number, u.ID)
		code = "issue-silenciado"
	case "todo":
		err = s.issues.SubscribeAll(ctx, p, i.Number, u.ID)
		code = "issue-cada-comentario"
	case "quitar":
		_, err = s.issues.Unsubscribe(ctx, p, i.Number, u.ID)
		code = ""
	default:
		err = s.issues.Subscribe(ctx, p, i.Number, u.ID)
	}
	s.issueBack(w, r, ref, i, err, code, "avisos")
}

// issuePin: «Fijar arriba» y «Desfijar» de la ficha (triaje). Campo: accion = fijar | desfijar.
func (s *Server) issuePin(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	ctx, p := r.Context(), convProject(ref)
	var err error
	code := "issue-fijado"
	if r.FormValue("accion") == "desfijar" {
		err = s.issues.Unpin(ctx, p, i.Number, convActor(u))
		code = "issue-desfijado"
	} else {
		err = s.issues.Pin(ctx, p, i.Number, convActor(u))
	}
	s.issueBack(w, r, ref, i, err, code, "")
}

func (s *Server) issueState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	if !isAuthor(i, &u) && !s.can(ctx, &u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	if r.FormValue("accion") == "cerrar" && r.FormValue("por_cambio") != "" {
		vm, verr := s.loadIssue(ctx, ref, &u, i.Number, conv.PageRequest{})
		if verr != nil {
			s.issueBack(w, r, ref, i, verr, "", "")
			return
		}
		tx, _ := strconv.ParseUint(r.FormValue("por_cambio"), 10, 64)
		k := slices.IndexFunc(vm.Lands, func(l issues.LandLink) bool {
			return issueNotClosed(vm, l) && l.Tx == tx && l.Project == r.FormValue("de")
		})
		if k < 0 || !issueCanCloseForChange(vm) {
			s.deny(w, r, ref)
			return
		}
		code := s.closeWarn(ctx, ref, i)
		s.issueBack(w, r, ref, i, s.issues.CloseForChange(ctx, convProject(ref), i.Number, convActor(u), vm.Lands[k].ProjectID, tx), code, "")
		return
	}
	if r.FormValue("accion") == "cerrar" && r.FormValue("sin_pruebas") != "" {
		// Lo que la ficha no ofrece tampoco se hace por el formulario.
		vm, verr := s.loadIssue(ctx, ref, &u, i.Number, conv.PageRequest{})
		if verr != nil {
			s.issueBack(w, r, ref, i, verr, "", "")
			return
		}
		if !issueCanCloseByHand(vm) {
			s.deny(w, r, ref)
			return
		}
		code := s.closeWarn(ctx, ref, i)
		s.issueBack(w, r, ref, i, s.issues.CloseWithoutTests(ctx, convProject(ref), i.Number, convActor(u)), code, "")
		return
	}
	var err error
	code := "issue-cerrado"
	if r.FormValue("accion") == "reabrir" {
		err = s.reopenIssue(ctx, ref, u, i, false) // este formulario no lleva comentario
		code = "issue-reabierto"
	} else {
		code = s.closeWarn(ctx, ref, i)
		err = s.issues.Close(ctx, convProject(ref), i.Number, convActor(u), closeReason(r), dupOf(r))
	}
	s.issueBack(w, r, ref, i, err, code, "")
}

func (s *Server) issueLabel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.FormValue("etiqueta"))
	if err != nil {
		s.issueBack(w, r, ref, i, labels.ErrNotFound, "", "etiquetas")
		return
	}
	sub := issueSubject(ref, i.Number)
	if r.FormValue("accion") == "quitar" {
		_, err = s.labels.Remove(r.Context(), sub, id, convActor(u))
	} else {
		_, err = s.labels.Apply(r.Context(), sub, id, convActor(u))
	}
	if err == nil {
		_ = s.issues.Touch(r.Context(), convProject(ref), i.Number)
	}
	s.issueBack(w, r, ref, i, err, "", "etiquetas")
}

func (s *Server) issueLink(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	sub := issueSubject(ref, i.Number)
	var err error
	if id, perr := strconv.ParseInt(r.FormValue("quitar"), 10, 64); perr == nil {
		err = s.conv.RemoveLink(r.Context(), sub, convActor(u), id)
	} else {
		err = s.conv.AddLink(r.Context(), sub, convActor(u), r.FormValue("rel"), r.FormValue("destino"))
	}
	s.issueBack(w, r, ref, i, err, "", "enlaces")
}

func (s *Server) issueAssign(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	p := convProject(ref)
	var err error
	code := ""
	anchor := "asignados"
	if who := r.FormValue("quitar"); who != "" {
		err = s.issues.Unassign(ctx, p, i.Number, convActor(u), who)
	} else {
		who := r.FormValue("asignado")
		if name, typed := r.Form["agente"]; typed {
			who = strings.Join(name, "")
			err = s.issues.AssignAgent(ctx, p, i.Number, convActor(u), who)
		} else {
			err = s.issues.Assign(ctx, p, i.Number, convActor(u), who)
		}
		if err == nil {
			// Con un agente, lo siguiente es su encargo: se vuelve a ese panel.
			if a, aerr := s.issues.Load(ctx, p, i.Number); aerr == nil {
				for _, x := range a.Assignees {
					if x.Kind == "agent" && strings.EqualFold(x.Name, strings.TrimPrefix(strings.TrimSpace(who), "@")) {
						anchor = "trabajando"
					}
				}
			}
			if au, aerr := s.q.AssigneeUser(ctx, strings.TrimPrefix(strings.TrimSpace(who), "@")); aerr == nil && au.Kind == "agent" &&
				!s.authz.Can(ctx, authz.ActorOf(au), authz.ProjectRead, authz.ProjectRes(ref.Project)) {
				code = "issue-sin-acceso"
			}
		}
	}
	s.issueBack(w, r, ref, i, err, code, anchor)
}

func (s *Server) issueMilestone(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	var id *uuid.UUID
	if v, err := uuid.Parse(r.FormValue("hito")); err == nil {
		id = &v
	}
	err := s.issues.SetMilestone(r.Context(), convProject(ref), i.Number, convActor(u), id)
	s.issueBack(w, r, ref, i, err, "", "hito")
}

func (s *Server) issueLock(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	var err error
	lock, action := r.FormValue("accion") != "desbloquear", "moderation.thread.unlock"
	if lock {
		action = "moderation.thread.lock"
		err = s.issues.Lock(r.Context(), convProject(ref), i.Number, convActor(u), r.FormValue("motivo"))
	} else {
		err = s.issues.Unlock(r.Context(), convProject(ref), i.Number, convActor(u))
	}
	if err == nil && lock != i.Locked {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "issue", ResourceID: ref.Project.Slug + "#" + strconv.Itoa(i.Number),
			IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	s.issueBack(w, r, ref, i, err, "", "")
}

func (s *Server) issueKind(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	var err error
	if r.FormValue("aceptado") != "" {
		err = s.issues.SetAccepted(r.Context(), convProject(ref), i.Number, convActor(u), r.FormValue("aceptado") == "1")
	}
	if err == nil && r.FormValue("tipo") != "" {
		err = s.issues.SetKind(r.Context(), convProject(ref), i.Number, convActor(u), r.FormValue("tipo"))
	}
	if err == nil && r.PostForm.Has("tipo_issue") { // vacío: quitarlo
		err = s.issues.SetType(r.Context(), convProject(ref), i.Number, convActor(u), r.PostFormValue("tipo_issue"))
	}
	if err == nil && r.PostForm.Has("estimacion") { // vacío: quitarla
		err = s.issues.SetEstimate(r.Context(), convProject(ref), i.Number, convActor(u), r.PostFormValue("estimacion"))
	}
	if err == nil && r.PostForm.Has("vence") { // vacío: quitarla
		err = s.issues.SetDue(r.Context(), convProject(ref), i.Number, convActor(u), r.PostFormValue("vence"))
	}
	s.issueBack(w, r, ref, i, err, "", "")
}

// ---------- sub-issues y dependencias ----------

// closeWarn devuelve el aviso con que se responde al cerrar: el de siempre, o el que recuerda que quedan sub-issues abiertos
// (avisa, no bloquea).
func (s *Server) closeWarn(ctx context.Context, ref ProjectRef, i issues.Issue) string {
	p := convProject(ref)
	if rel, err := s.issues.Relations(ctx, p, i.Number); err == nil && rel.OpenChildren() > 0 {
		return "issue-cerrado-con-hijos"
	}
	if out, err := s.issues.Cross(ctx, p, i.Number); err == nil && out.OpenSubIssues() > 0 { // solo los que quien cierra lee
		return "issue-cerrado-con-hijos"
	}
	return "issue-cerrado"
}

// issueRef lee «#7» o «7» de un campo del formulario.
func issueRef(v string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(v), "#"))
	return n, err == nil && n > 0
}

// issueParent: «Padre» en la ficha del hijo. Campos: padre (#N) o quitar=1.
func (s *Server) issueParent(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	p, actor := convProject(ref), convActor(u)
	var err error
	code := "rel-ok"
	if slug, n, other := crossIssueRef(r.FormValue("quitar")); other { // el padre de otro proyecto
		s.issueCross(w, r, ref, u, i, issues.RelParent, slug, n, true, "sub-issues")
		return
	}
	if r.FormValue("quitar") != "" {
		err = s.issues.ClearParent(r.Context(), p, i.Number, actor)
	} else if slug, n, other := crossIssueRef(r.FormValue("padre")); other {
		s.issueCross(w, r, ref, u, i, issues.RelParent, slug, n, false, "sub-issues")
		return
	} else if n, good := issueRef(r.FormValue("padre")); good {
		err = s.issues.SetParent(r.Context(), p, i.Number, actor, n)
	} else {
		code = "rel-numero"
	}
	s.issueBack(w, r, ref, i, err, code, "sub-issues")
}

// issueChildren: «Sub-issues» en la ficha del padre. Campos: agregar (#N), quitar (N), mover (N) con hacia=arriba|abajo o
// titulo (abre un hijo nuevo aquí mismo).
func (s *Server) issueChildren(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	p, actor := convProject(ref), convActor(u)
	var err error
	code := "rel-ok"
	// `otro#12` en añadir o quitar es un sub-issue de otro proyecto (issues_cross.go).
	for field, remove := range map[string]bool{"quitar": true, "agregar": false} {
		if slug, n, other := crossIssueRef(r.FormValue(field)); other {
			s.issueCross(w, r, ref, u, i, issues.RelSubIssue, slug, n, remove, "sub-issues")
			return
		}
	}
	switch {
	case r.FormValue("mover") != "":
		delta := 1
		if r.FormValue("hacia") == "arriba" {
			delta = -1
		}
		if n, good := issueRef(r.FormValue("mover")); good {
			err = s.issues.MoveChild(ctx, p, i.Number, n, delta)
			code = "rel-ordenado"
		} else {
			code = "rel-numero"
		}
	case r.FormValue("quitar") != "":
		if n, good := issueRef(r.FormValue("quitar")); good {
			err = s.issues.ClearParentOf(ctx, p, i.Number, actor, n)
		} else {
			code = "rel-numero"
		}
	case strings.TrimSpace(r.FormValue("titulo")) != "":
		_, err = s.issues.CreateChild(ctx, p, i.Number, actor, issues.CreateInput{Title: r.FormValue("titulo")})
		code = "rel-hijo-creado"
	default:
		if n, good := issueRef(r.FormValue("agregar")); good {
			err = s.issues.SetParent(ctx, p, n, actor, i.Number)
		} else {
			code = "rel-numero"
		}
	}
	s.issueBack(w, r, ref, i, err, code, "sub-issues")
}

// issueDeps: «Dependencias». Campos: rel (bloqueado-por | bloquea) y destino (#N u otro#N), o quitar (N u otro#N) con su rel.
func (s *Server) issueDeps(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	p, actor := convProject(ref), convActor(u)
	blockedBy := r.FormValue("rel") != "bloquea"
	var err error
	code := "rel-ok"
	// `otro#12` es de otro proyecto de la organización (issues_cross.go).
	rel := issues.RelBlockedBy
	if !blockedBy {
		rel = issues.RelBlocks
	}
	if slug, n, good := crossIssueRef(r.FormValue("quitar")); good {
		s.issueCross(w, r, ref, u, i, rel, slug, n, true, "dependencias")
		return
	}
	if slug, n, good := crossIssueRef(r.FormValue("destino")); good && r.FormValue("quitar") == "" {
		s.issueCross(w, r, ref, u, i, rel, slug, n, false, "dependencias")
		return
	}
	if q := r.FormValue("quitar"); q != "" {
		n, good := issueRef(q)
		switch {
		case !good:
			code = "rel-numero"
		case blockedBy:
			err = s.issues.RemoveBlocker(ctx, p, i.Number, actor, n)
		default:
			err = s.issues.RemoveBlocking(ctx, p, i.Number, actor, n)
		}
	} else if n, good := issueRef(r.FormValue("destino")); !good {
		code = "rel-numero"
	} else if blockedBy {
		err = s.issues.AddBlocker(ctx, p, i.Number, actor, n)
	} else {
		err = s.issues.AddBlocking(ctx, p, i.Number, actor, n)
	}
	s.issueBack(w, r, ref, i, err, code, "dependencias")
}

// ---------- lote ----------

func (s *Server) issueBulk(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	_ = r.ParseForm()
	nums := issues.ParseNumbers(r.Form["n"])
	back := ref.Base() + "/issues"
	if v := r.FormValue("volver"); strings.HasPrefix(v, back) && !strings.ContainsAny(v, "\r\n") {
		back = v
	}
	if len(nums) == 0 {
		s.setFlash(w, "lote-nada")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	a := issues.BulkAction{Do: r.FormValue("accion")}
	if a.Do == "mover" {
		s.issueBulkMove(w, r, ref, u, nums, back) // issues_lote.go
		return
	}
	switch a.Do {
	case "etiquetar", "desetiquetar":
		a.Value = r.FormValue("valor-etiqueta")
	case "asignar", "desasignar":
		a.Value = r.FormValue("valor-asignado")
	case "hito":
		a.Value = r.FormValue("valor-hito")
	case "columna":
		a.Value = r.FormValue("valor-columna")
	case "padre":
		a.Value = r.FormValue("valor-padre")
	case "bloqueado-por":
		a.Value = r.FormValue("valor-bloqueador")
	case "cola":
		a.Value = r.FormValue("valor-prioridad")
	}
	if a.Do == "padre" || a.Do == "bloqueado-por" {
		if _, good := issueRef(a.Value); !good { // sin destino válido no se toca nada y la selección se queda
			s.setFlash(w, "rel-numero")
			http.Redirect(w, r, bulkBack(back, bulkReport{Action: a.Do, Marked: nums}), http.StatusSeeOther)
			return
		}
	}
	switch a.Do {
	case "cerrar":
		a.Do, a.Value = "close", issues.Resolved
	case "cerrar-no-se-hara":
		a.Do, a.Value = "close", issues.NotPlanned
	case "reabrir":
		a.Do = "reopen"
	case "etiquetar":
		a.Do = "label"
	case "desetiquetar":
		a.Do = "unlabel"
	case "asignar":
		a.Do = "assign"
	case "desasignar":
		a.Do = "unassign"
	case "hito":
		a.Do = "milestone"
	case "columna":
		a.Do = "status"
	case "padre":
		a.Do = "parent"
	case "bloqueado-por":
		a.Do = "blocked_by"
	case "cola":
		a.Do = "queue"
	case "sacar-cola":
		a.Do = "dequeue"
	}
	res := s.issues.Bulk(ctx, convProject(ref), nums, convActor(u), a)
	if a.Do == "parent" || a.Do == "blocked_by" {
		rep := bulkReportOf(a, res)
		s.setFlash(w, rep.flash())
		http.Redirect(w, r, bulkBack(back, rep), http.StatusSeeOther)
		return
	}
	code := "lote-ok"
	if len(res.Failed) > 0 || (len(res.Skipped) > 0 && len(res.Done) > 0) {
		code = "lote-parcial"
	}
	if a.Do == "queue" || a.Do == "dequeue" {
		code = bulkQueueFlash(a.Do, res) // issues_lote.go
	}
	s.setFlash(w, code)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// ---------- tablero ----------

// BoardCard es una tarjeta del tablero tal como la lee la isla.
type BoardCard struct {
	ID        string   `json:"id"`  // lo que el servidor entiende al mover la tarjeta ({mover}/{id}/mover)
	Ref       string   `json:"ref"` // lo que ve la persona junto al título: #12, acuario#12 o borrador
	Title     string   `json:"titulo"`
	Kind      string   `json:"tipo"`
	Col       string   `json:"col"`
	Href      string   `json:"href,omitempty"`
	Closed    bool     `json:"cerrado,omitempty"`
	Extras    []string `json:"extras,omitempty"`
	Labels    []string `json:"etiquetas"`
	Colors    []string `json:"colores"`
	Assignees []string `json:"asignados"`
	Agents    []bool   `json:"agentes"`
	Comments  int      `json:"comentarios"`
	Reason    string   `json:"motivo,omitempty"`
	Milestone string   `json:"hito,omitempty"`
	SubDone   int      `json:"subCerrados,omitempty"`  // sub-issues cerrados
	SubTotal  int      `json:"subTotal,omitempty"`     // sub-issues
	Blocked   int      `json:"bloqueadores,omitempty"` // bloqueadores abiertos (>0: bloqueado)
	Points    float64  `json:"puntos,omitempty"`       // para la suma de la columna (tableros de planificación)
}

// BoardCol es una columna: id para el servidor, título para la persona.
type BoardCol struct {
	ID    string `json:"id"`
	Title string `json:"titulo"`
	Hint  string `json:"ayuda,omitempty"`
	// Con tope: cuántas tarjetas hay de más sin pintar, y los enlaces para verlas (más en el tablero, o todas en la lista).
	Rest int    `json:"resto,omitempty"`
	More string `json:"mas,omitempty"`
	All  string `json:"todas,omitempty"`
	// Tableros de planificación: límite de la columna y cuántos de sus ítems deja fuera el filtro (cuentan para el límite).
	Max int `json:"limite,omitempty"`
	Out int `json:"fuera,omitempty"`
	// RestPoints es lo que suman las que no se pintan.
	RestPoints float64 `json:"puntosResto,omitempty"`
}

// BoardData es lo que se entrega a la isla.
type BoardData struct {
	Mode  string      `json:"modo"`
	Group string      `json:"grupo,omitempty"`
	Move  string      `json:"mover"`
	Cols  []BoardCol  `json:"columnas"`
	Cards []BoardCard `json:"tarjetas"`
	Can   bool        `json:"puede"`
	// Unit es cómo se llama lo que suman las columnas («Puntos» o el campo de esfuerzo); vacío si no hay nada que sumar.
	Unit string `json:"unidad,omitempty"`
	// Order dice que las tarjetas se pueden reordenar dentro de una columna (el servidor guarda el orden manual).
	Order bool `json:"ordena,omitempty"`
	// Select pone una casilla en cada tarjeta, para cambiar varias a la vez (tableros de planificación).
	Select bool `json:"marca,omitempty"`
	// New es el formulario «Añadir aquí» de cada columna; nil si quien mira no puede añadir.
	New *BoardNew `json:"nuevo,omitempty"`
}

// IssueBoardVM es el dato de la página del tablero.
type IssueBoardVM struct {
	Page
	Perms  issuePerms
	Data   BoardData
	Q      issues.Query
	QText  string
	Mode   string
	Group  string
	Groups []string
	Base   string
	Capped bool

	OpenTotal      int
	MilestoneCount int
}

func labelGroups(ls []labels.Label) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range ls {
		if g, _, ok := strings.Cut(l.Name, ":"); ok && g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

func (s *Server) issueBoard(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.issuePage0(ctx, ref, u, "Tablero", Crumb{Label: "Tablero"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Active = "tablero"
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	p := convProject(ref)
	q := issues.ParseQuery(r.URL.Query().Get("q"))
	q.State = ""
	all, err := s.labels.Effective(ctx, p)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return
	}
	vm := IssueBoardVM{Page: pg, Perms: s.issuePerms(ctx, u, ref), Q: q, QText: q.String(), Mode: "estado", Base: ref.Base() + "/issues", Groups: labelGroups(all)}
	vm.OpenTotal, vm.MilestoneCount = s.issueTabCounts(ctx, ref)
	if g := r.URL.Query().Get("grupo"); g != "" && containsStr(vm.Groups, g) {
		vm.Mode, vm.Group = "etiqueta", g
	}
	data := BoardData{Mode: vm.Mode, Group: vm.Group, Move: vm.Base, Can: vm.Perms.Triage}
	card := func(i issues.Issue, col string) BoardCard {
		c := BoardCard{ID: strconv.Itoa(i.Number), Ref: "#" + strconv.Itoa(i.Number), Title: i.Title, Kind: i.Kind, Col: col, Href: issueBase(ref, i.Number), Closed: !i.Open(), Comments: i.Comments, Milestone: i.MilestoneTitle,
			Labels: []string{}, Colors: []string{}, Assignees: []string{}, Agents: []bool{}}
		for _, l := range i.Labels {
			c.Labels = append(c.Labels, l.Name)
			c.Colors = append(c.Colors, l.Color)
		}
		for _, a := range i.Assignees {
			c.Assignees = append(c.Assignees, a.Name)
			c.Agents = append(c.Agents, a.Kind == "agent")
		}
		if !i.Open() {
			c.Reason = issues.ReasonLabel(i.CloseReason)
		}
		c.SubDone, c.SubTotal = i.SubClosed, i.SubTotal
		if i.Type != "" {
			c.Extras = append(c.Extras, i.Type)
		}
		if i.EstimateLabel != "" {
			c.Extras = append(c.Extras, issues.EstimateText(i.EstimateLabel))
		}
		if i.Blocked() {
			c.Blocked = i.OpenBlockers
		}
		return c
	}
	limit := columnLimit(r)
	// column pide una columna: sus primeras tarjetas y cuántas quedan sin pintar. all es la búsqueda de la lista que las tiene todas.
	column := func(id, state, status, sort string, max int) (rest int, more, all string, err error) {
		cq := q
		cq.State = state
		if status != "" {
			if q.Status != "" && q.Status != status {
				return 0, "", "", nil
			}
			cq.Status = status
		}
		if sort != "" {
			cq.Sort = sort
		}
		list, total, err := s.issues.Column(ctx, p, cq, max)
		if err != nil {
			return 0, "", "", err
		}
		for _, i := range list {
			data.Cards = append(data.Cards, card(i, id))
		}
		if total <= len(list) {
			return 0, "", "", nil
		}
		if state == "open" {
			more = moreHref(r, limit)
		}
		return total - len(list), more, issuesHref(vm.Base, cq.String()), nil
	}
	if vm.Mode == "estado" {
		data.Cols = []BoardCol{{ID: "todo", Title: "Por hacer"}, {ID: "doing", Title: "En curso", Hint: "alguien lo está trabajando"}, {ID: "review", Title: "Para revisar"}, {ID: "closed", Title: "Cerrados", Hint: "los últimos 30"}}
		for n := range data.Cols {
			c := &data.Cols[n]
			state, status, sort, max := "open", c.ID, "", limit
			if c.ID == "closed" {
				state, status, sort, max = "closed", "", "actualizados", 30
			}
			if c.Rest, c.More, c.All, err = column(c.ID, state, status, sort, max); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los issues", err.Error())
				return
			}
		}
	} else {
		openQ := q
		openQ.State = "open"
		open, err := s.issues.All(ctx, p, openQ, 300)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los issues", err.Error())
			return
		}
		vm.Capped = len(open) == 300
		byName := map[string]string{}
		for _, l := range all {
			if g, rest, ok := strings.Cut(l.Name, ":"); ok && g == vm.Group {
				data.Cols = append(data.Cols, BoardCol{ID: l.ID.String(), Title: strings.TrimSpace(strings.TrimPrefix(rest, ":"))}) // «grupo::valor» también
				byName[l.Name] = l.ID.String()
			}
		}
		data.Cols = append(data.Cols, BoardCol{ID: "", Title: "Sin " + vm.Group})
		for _, i := range open {
			col := ""
			for _, l := range i.Labels {
				if id, ok := byName[l.Name]; ok {
					col = id
					break
				}
			}
			data.Cards = append(data.Cards, card(i, col))
		}
	}
	vm.Data = data
	s.touch(ref)
	s.render(w, r, http.StatusOK, issueBoardView(vm))
}

func containsStr(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// issueMove es el destino del arrastre del tablero: JSON {"col": "doing"} (modo estado) o {"col": "<id de etiqueta>", "grupo": "prioridad"}.
func (s *Server) issueMove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	var in struct {
		Col   string `json:"col"`
		Group string `json:"grupo"`
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(r.Body).Decode(&in)
	} else {
		in.Col, in.Group = r.FormValue("col"), r.FormValue("grupo")
	}
	p, actor := convProject(ref), convActor(u)
	var err error
	switch {
	case in.Group == "":
		switch in.Col {
		case "closed":
			if i.Open() {
				err = s.issues.Close(ctx, p, i.Number, actor, issues.Resolved, 0)
			}
		case "todo", "doing", "review":
			if !i.Open() {
				err = s.issues.Reopen(ctx, p, i.Number, actor)
			}
			if err == nil {
				err = s.issues.SetStatus(ctx, p, i.Number, actor, in.Col)
			}
		default:
			err = issues.ErrStatus
		}
	default:
		err = s.moveLabel(ctx, ref, i, actor, in.Group, in.Col)
	}
	if err != nil {
		if s.overLimit(w, r, err) {
			return
		}
		status, msg := http.StatusUnprocessableEntity, err.Error()
		if !isMoveRefusal(err) {
			status, msg = http.StatusInternalServerError, ownFault(ctx, "Es un fallo nuestro. La tarjeta volvió a su sitio; inténtalo otra vez.", err)
		}
		s.writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	s.issueBack(w, r, ref, i, nil, "", "")
}

// isMoveRefusal dice si un movimiento del tablero no se hizo por lo pedido (y su texto se puede leer).
func isMoveRefusal(err error) bool {
	return errors.Is(err, issues.ErrStatus) || errors.Is(err, labels.ErrNotFound) || issueFlash(err) != issueFlash(errors.New("?"))
}

// moveLabel pone la etiqueta del grupo elegida y quita las otras del mismo grupo (col vacío: las quita todas).
func (s *Server) moveLabel(ctx context.Context, ref ProjectRef, i issues.Issue, actor conv.Actor, group, col string) error {
	p := convProject(ref)
	cur, err := s.issues.Load(ctx, p, i.Number)
	if err != nil {
		return err
	}
	sub := issueSubject(ref, i.Number)
	var want uuid.UUID
	if col != "" {
		if want, err = uuid.Parse(col); err != nil {
			return labels.ErrNotFound
		}
	}
	for _, l := range cur.Labels {
		if g, _, ok := strings.Cut(l.Name, ":"); ok && g == group && l.ID != want {
			if _, err := s.labels.Remove(ctx, sub, l.ID, actor); err != nil {
				return err
			}
		}
	}
	if col != "" {
		if _, err := s.labels.Apply(ctx, sub, want, actor); err != nil {
			return err
		}
	}
	return nil
}

// issueTabCounts son los números de las pestañas: issues abiertos y hitos.
func (s *Server) issueTabCounts(ctx context.Context, ref ProjectRef) (open, milestones int) {
	rows, _ := s.q.CountIssues(ctx, ref.Project.ID)
	for _, c := range rows {
		if c.State == "open" {
			open = int(c.N)
		}
	}
	ms, _ := s.issues.Milestones(ctx, convProject(ref))
	return open, len(ms)
}

// ---------- hitos ----------

// MilestonesVM es el dato de la página de hitos.
type MilestonesVM struct {
	Page
	Perms      issuePerms
	Milestones []issues.Milestone
	Edit       *issues.Milestone
	Draft      *issues.MilestoneInput // lo escrito en un envío que no pasó
	Now        time.Time
	Base       string
	OpenTotal  int
}

func (s *Server) milestonesPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	edit, _ := uuid.Parse(r.URL.Query().Get("editar"))
	s.renderMilestones(w, r, ref, u, http.StatusOK, edit, nil, "")
}

// renderMilestones pinta los hitos; con draft, el formulario vuelve con lo escrito y el aviso flash.
func (s *Server) renderMilestones(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, status int, edit uuid.UUID, draft *issues.MilestoneInput, flash string) {
	ctx := r.Context()
	pg, err := s.issuePage0(ctx, ref, u, "Hitos", Crumb{Label: "Hitos"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Active = "hitos"
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	if f, ok := flashTexts[flash]; ok {
		pg.FlashKind, pg.Flash = f[0], f[1]
	}
	ms, err := s.issues.Milestones(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los hitos", err.Error())
		return
	}
	vm := MilestonesVM{Page: pg, Perms: s.issuePerms(ctx, u, ref), Milestones: ms, Now: time.Now(), Base: ref.Base(), Draft: draft}
	vm.OpenTotal, _ = s.issueTabCounts(ctx, ref)
	for i := range ms {
		if ms[i].ID == edit {
			vm.Edit = &ms[i]
		}
	}
	s.render(w, r, status, milestonesView(vm))
}

func milestoneInput(r *http.Request) issues.MilestoneInput {
	return issues.MilestoneInput{Title: r.FormValue("titulo"), Description: r.FormValue("descripcion"), Due: r.FormValue("fecha")}
}

func (s *Server) milestoneCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	in := milestoneInput(r)
	if _, err := s.issues.CreateMilestone(r.Context(), convProject(ref), convActor(u), in); err != nil {
		if !s.overLimit(w, r, err) {
			s.renderMilestones(w, r, ref, &u, http.StatusUnprocessableEntity, uuid.Nil, &in, issueFlash(err))
		}
		return
	}
	s.setFlash(w, "hito-ok")
	http.Redirect(w, r, ref.Base()+"/hitos", http.StatusSeeOther)
}

func (s *Server) milestoneEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	code := "issue-hito"
	if err == nil {
		in := milestoneInput(r)
		if err := s.issues.UpdateMilestone(r.Context(), convProject(ref), convActor(u), id, in); err != nil {
			if !s.overLimit(w, r, err) {
				s.renderMilestones(w, r, ref, &u, http.StatusUnprocessableEntity, id, &in, issueFlash(err))
			}
			return
		}
		code = "hito-ok"
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/hitos", http.StatusSeeOther)
}

func (s *Server) milestoneState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	code := "hito-ok"
	reopen, move := r.FormValue("accion") == "reabrir", r.FormValue("abiertas")
	switch {
	case err != nil:
		code = "issue-hito"
	case !reopen && move != "": // cerrar pasando las abiertas (hito_cierre.go)
		var to *uuid.UUID
		to, err = s.issues.MoveTarget(r.Context(), convProject(ref), move)
		if err == nil {
			_, err = s.issues.CloseMilestone(r.Context(), convProject(ref), convActor(u), id, to)
		}
		if code = "hito-pasadas"; err != nil {
			code = issueFlash(err)
		}
	default:
		if err := s.issues.SetMilestoneOpen(r.Context(), convProject(ref), convActor(u), id, reopen); err != nil {
			code = issueFlash(err)
		}
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/hitos", http.StatusSeeOther)
}

func (s *Server) milestoneDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	code := "hito-borrado"
	if err != nil {
		code = "issue-hito"
	} else if err := s.issues.DeleteMilestone(r.Context(), convProject(ref), authz.ActorOf(u), id); err != nil {
		code = issueFlash(err)
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/hitos", http.StatusSeeOther)
}

// securityLabels son los nombres de etiqueta con los que un issue nuevo avisa al momento a quien mantiene.
var securityLabels = []string{"seguridad", "security"}

// issueNotice es el hecho «se abrió un issue» con lo que necesita el aviso a quien mantiene: el enlace, el día del resumen, a
// quién no avisar (quien lo abrió) y si corre prisa. Si las etiquetas no se pueden leer, va al resumen.
func (s *Server) issueNotice(ctx context.Context, p conv.Project, actor conv.Actor, number int, labelIDs []uuid.UUID) notify.Event {
	ev := issueOpened(p, actor, number, labelIDs)
	ev.Href = p.Base() + "/issues/" + strconv.Itoa(number)
	ev.Data["day"] = time.Now().UTC().Format(time.DateOnly)
	if actor.UserID != nil {
		ev.Except = []uuid.UUID{*actor.UserID}
	}
	if len(labelIDs) == 0 {
		return ev
	}
	all, err := s.labels.Effective(ctx, p)
	if err != nil {
		slog.Warn("avisos: no se pudieron leer las etiquetas del issue", "proyecto", p.Slug, "issue", number, "error", err)
		return ev
	}
	for _, l := range all {
		if slices.Contains(labelIDs, l.ID) && slices.ContainsFunc(securityLabels, func(n string) bool { return strings.EqualFold(n, l.Name) }) {
			ev.Data["urgent"] = true
			ev.Body = "Lleva la etiqueta «" + l.Name + "»."
		}
	}
	return ev
}

// issueOpened es el hecho «se abrió un issue»: sale por webhook y avisa a quien mantiene.
func issueOpened(p conv.Project, actor conv.Actor, number int, labelIDs []uuid.UUID) notify.Event {
	ids := make([]string, len(labelIDs))
	for i, id := range labelIDs {
		ids[i] = id.String()
	}
	data := map[string]any{"number": number, "labels": ids}
	if actor.UserID != nil {
		data["actor_id"] = actor.UserID.String()
	}
	return notify.Event{Project: store.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}, Kind: notify.KindIssueOpened, Actor: actor.Name,
		Title: "Issue #" + strconv.Itoa(number) + " abierto", Data: data,
		Key: "issue-abierto:" + p.ID.String() + ":" + strconv.Itoa(number)}
}
