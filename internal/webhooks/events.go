// Package webhooks entrega los eventos de jighub a direcciones externas: por proyecto o por organización, firmados con
// HMAC-SHA256 y marca de tiempo, con reintentos de retroceso exponencial (River), historial de entregas y pausa automática
// tras fallos. También da formato Slack, Discord, Teams y Telegram a los mismos eventos. Guía: docs/WEBHOOKS.md.
//
// De dónde salen los eventos: del Hub de notificaciones (`events` de jig vistos por el Watcher: land, incidente, reversión,
// reparo, aprobación), de las corridas del verificador (verde y rojo), y de la conversación (issues, comentarios,
// propuestas) por el gancho de conv. Quien emite no decide a quién llega: lo decide la lista de eventos de cada webhook.
package webhooks

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/congelacion"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// Tipos de evento. Los nombres son estables: son parte de la API pública.
const (
	Ping            = "ping"
	LandCreated     = "land.created"
	VerifyGreen     = "verify.green"
	VerifyRed       = "verify.red"
	IncidentOpened  = "incident.opened"
	IncidentClosed  = "incident.closed"
	Revert          = "revert"
	HistoryUploaded = "history.uploaded" // una subida de historia git, entera: no sale un land.created por confirmación
	ReviewConcern   = "review.concern"
	ApprovalPending = "approval.pending"
	ApprovalDecided = "approval.decided" // lo que esperaba aprobación ya tiene resultado
	IssueOpened     = "issue.opened"
	IssueClosed     = "issue.closed"
	IssueReopened   = "issue.reopened"
	CommentCreated  = "comment.created"
	// Un comentario publicado cambia o se borra. No llevan el texto: se pide por su ruta, con los permisos de ese momento.
	CommentEdited  = "comment.edited"
	CommentDeleted = "comment.deleted"
	// Una versión publicada se retira (tiene un fallo grave o no se debió publicar) o se vuelve a ofrecer.
	ReleaseWithdrawn = "release.withdrawn"
	ReleaseRestored  = "release.restored"
	// Cambia el título, las notas o la marca de preliminar de una versión publicada.
	ReleaseEdited = "release.edited"
	// Troncos y marcadores que cambian desde jighub (web, API, MCP o `jh`); lo de `jig` directo no sale.
	TrunkCreated  = trunks.TrunkCreated
	TrunkClosed   = trunks.TrunkClosed
	MarkerCreated = trunks.MarkerCreated
	MarkerMoved   = trunks.MarkerMoved
	MarkerDeleted = trunks.MarkerDeleted
	// Un issue se va a otro proyecto (allí sale como issue.opened).
	IssueTransferred = "issue.transferred"
	// Un hito se cierra o se reabre.
	MilestoneClosed   = "milestone.closed"
	MilestoneReopened = "milestone.reopened"
	// Ventanas de congelación: se pone (también la de la semana siguiente de una semanal) o se quita antes de acabar. Al empezar
	// o vencer sola no sale nada: las horas van en `data`.
	FreezeCreated = "freeze.created"
	FreezeEnded   = "freeze.ended"
	// Pases para saltarse una congelación: se pide, y se abre, se niega o se retira (`state` dice cuál). Sin el motivo.
	FreezePassRequested = "freeze.pass_requested"
	FreezePassDecided   = "freeze.pass_decided"
	// Revisión de un cambio o de una propuesta: se pide, se da (visto bueno o veredicto), se retira o descarta un veredicto, y
	// se cierra un reparo. Ponerlo es review.concern.
	ReviewRequested = "review.requested"
	ReviewSubmitted = "review.submitted"
	ReviewDismissed = "review.dismissed"
	// Se quita una petición de revisión sin contestar: la retira quien la pidió o se quita a quien se le pidió.
	ReviewRequestRemoved = "review.request_removed"
	ConcernResolved      = "review.concern_resolved"
	// Asignados y etiquetas de un issue, una propuesta, un cambio o una discusión: `subject` dice de cuál.
	AssigneeAdded   = "assignee.added"
	AssigneeRemoved = "assignee.removed"
	LabelAdded      = "label.added"
	LabelRemoved    = "label.removed"
	// Discusiones: se abre una, o una pregunta recibe respuesta aceptada o se queda sin ella.
	DiscussionCreated    = "discussion.created"
	DiscussionAnswered   = "discussion.answered"
	DiscussionUnanswered = "discussion.unanswered"
	DiscussionClosed     = "discussion.closed"
	DiscussionReopened   = "discussion.reopened"
	// Una conversación (issue, propuesta, discusión o cambio) se bloquea o se vuelve a abrir.
	ConversationLocked   = "conversation.locked"
	ConversationUnlocked = "conversation.unlocked"
	// El límite temporal de quién puede participar en el proyecto (community.SetLimit), o en todos los de su organización
	// (community.SetOrgLimit): entonces sale en cada uno con `scope` = organization.
	InteractionLimited = "interaction.limited"
	InteractionLifted  = "interaction.lifted"
	// Alguien sin rol ni trabajo aceptado escribe o abre por primera vez algo en el proyecto (arrival.go).
	ContributorNew   = "contributor.new"
	ProposalOpened   = "proposal.opened"
	ProposalUpdated  = "proposal.updated"
	ProposalMerged   = "proposal.merged"
	ProposalClosed   = "proposal.closed"
	ProposalReopened = "proposal.reopened"
	// «Unir cuando pase» se cancela: a mano, o sola porque ya no puede cumplirse.
	ProposalAutoMergeCanceled = "proposal.automerge_canceled"
	ReleasePublished          = "release.published"
	CheckReported             = "check.reported"
	PackagePublished          = "package.published"
	PackageRetracted          = "package.retracted"
	Deployment                = "deployment" // entornos y despliegues (despliegues.go); qué pasó va en `action`
	// Un entorno se bloquea (no empieza nada salvo la vuelta atrás) o se desbloquea.
	EnvironmentLocked   = "environment.locked"
	EnvironmentUnlocked = "environment.unlocked"
	AnalysisSecurity    = "analysis.security"
	AnalysisRegression  = "analysis.regression"
	// Preguntas de los agentes (preguntas.go): solo quien las marca.
	QuestionAsked    = "question.asked"
	QuestionAnswered = "question.answered"
	// La cola de agentes (cola.go): solo quien lo marca.
	QueueAdded     = "queue.added"
	QueueExhausted = "queue.exhausted"
	// Lo que le pasa a una tarea de la cola (cola.go): la toman, la sueltan, la dejan de relevo, falla (caduca o se revierte su
	// cambio) o sale de la cola. Solo quien lo marca.
	QueueTaken    = "queue.taken"
	QueueReleased = "queue.released"
	QueueRelayed  = "queue.relayed"
	QueueFailed   = "queue.failed"
	QueueRemoved  = "queue.removed"
	// Ningún agente puede tomar una tarea que espera.
	QueueUnmatched = "queue.unmatched"
	// La cola se quedó sin tareas que repartir ni tomadas (cola.go): solo quien lo marca.
	QueueDrained = "queue.drained"
	// Una tarea llegó a su tope de tokens declarados o de tiempo (cola.go): solo quien lo marca.
	QueueCapped = "queue.capped"
	// Un agente parado por un tope, su horario o un presupuesto (cola.go): solo quien lo marca.
	AgentStopped = "agent.stopped"
	// Vuelve a poder actuar, o se le contuvo (paradas.go): solo quien lo marca.
	AgentResumed   = "agent.resumed"
	AgentContained = "agent.contained"
	// Un agente dice que está atascado (cola.go), una vez por atasco: solo quien lo marca, y sin su línea.
	AgentStuck = "agent.stuck"
	// Un agente acusó un recado (recados.go): solo quien lo marca, y sin el texto.
	AgentErrandRead = "agent.errand_read"
	// Tareas en runners (tareas_runner.go): acaba una ejecución, o una espera aprobación. Solo quien lo marca.
	TaskFinished = "task.finished"
	TaskHeld     = "task.held"
	// Un plan (issue con sub-tareas) se crea, o se cierra su última sub-tarea abierta (planes.go).
	PlanCreated   = "plan.created"
	PlanCompleted = "plan.completed"
	// Alertas de atasco (internal/atasco): solo quien las marca.
	SwarmStalled   = "swarm.stalled"
	SwarmRecovered = "swarm.recovered"
	// Algo conectado se paró solo (pausas.go): solo quien lo marca.
	WebhookPaused    = "webhook.paused"
	PushMirrorPaused = "push_mirror.paused"
	// Lo hecho con el proyecto fuera del código: los nombres son los de internal/hechos (hecho.go).
	ProjectVisibility = hechos.Visibility
	ProjectArchived   = hechos.Archived
	ProjectReopened   = hechos.Reopened
	ProjectRenamed    = hechos.Renamed
	ProjectForked     = hechos.Forked
	SiteEnabled       = hechos.SiteEnabled
	SiteDisabled      = hechos.SiteDisabled
	WikiCreated       = hechos.WikiCreated
	WikiEdited        = hechos.WikiEdited
	WikiDeleted       = hechos.WikiDeleted
	WikiRestored      = hechos.WikiRestored
	ProjectDerived    = hechos.Derived // en el original (hecho.go)
	// Notas de postmortem de un incidente, sin el texto.
	IncidentNoteAdded   = hechos.IncidentNoteAdded
	IncidentNoteDeleted = hechos.IncidentNoteDeleted

	ProjectCited       = "project.cited" // citas.go
	TokenUsageReported = "token_usage.reported"
	TokenUsageDeleted  = "token_usage.deleted"
	// Lo que pasa en un tronco de versión (troncos_version.go). Van aparte de `land.created` y `verify.*`, que son del principal:
	// quien despliega con ellos no debe recibir un arreglo de otra línea.
	TrunkLand  = "trunk.land"
	TrunkGreen = "trunk.green"
	TrunkRed   = "trunk.red"
)

// Wildcard en la lista de eventos de un webhook: todos los tipos, también los que se añadan, menos los que hay que marcar
// (Explicit).
const Wildcard = "*"

// Type describe un tipo de evento para los formularios y la referencia.
type Type struct {
	Name  string
	Label idioma.Texto
	// Exception marca lo que va en la selección por defecto de los formatos de chat: lo que pide atención humana.
	Exception bool
	// Data lista los campos de `data` (para la referencia de la API).
	Data string
}

// Types lista los tipos en el orden en que se muestran.
var Types = []Type{
	{LandCreated, textos.EnjambreAgentesEvLandCreated, false, "tx, agent, motive, task, url"},
	{HistoryUploaded, textos.EnjambreAgentesEvHistoryUploaded, false, "from, to, url"},
	{TrunkLand, textos.EnjambreAgentesEvTrunkLand, false, "trunk, tx, agent, motive, task, url"},
	{TrunkGreen, textos.EnjambreAgentesEvTrunkGreen, false, "trunk, tip, scope, duration_ms, url"},
	{TrunkRed, textos.EnjambreAgentesEvTrunkRed, true, "trunk, tip, scope, duration_ms, url"},
	{VerifyGreen, textos.EnjambreAgentesEvVerifyGreen, false, "tip, scope, duration_ms, url"},
	{VerifyRed, textos.EnjambreAgentesEvVerifyRed, true, "tip, scope, duration_ms, url"},
	{IncidentOpened, textos.EnjambreAgentesEvIncidentOpened, true, "id, trunk, summary, tests, suspects, url"},
	{IncidentClosed, textos.EnjambreAgentesEvIncidentClosed, true, "id, trunk, url"},
	{IncidentNoteAdded, textos.EnjambreAgentesEvIncidentNoteAdded, false, "id, note_id, trunk, agent, responsible, url"},
	{IncidentNoteDeleted, textos.EnjambreAgentesEvIncidentNoteDeleted, false, "id, note_id, trunk, agent, responsible, url"},
	{WebhookPaused, textos.EnjambreAgentesEvWebhookPaused, false, "id, reason, failures, url"},
	{PushMirrorPaused, textos.EnjambreAgentesEvPushMirrorPaused, false, "reason, url"},
	{Revert, textos.EnjambreAgentesEvRevert, true, "tx, revert_tx, trunk, agent, motive, summary, url"},
	{ReviewConcern, textos.EnjambreAgentesEvReviewConcern, true, "tx, by, text, url"},
	{ApprovalPending, textos.EnjambreAgentesEvApprovalPending, true, "id, agent, motive, trunk, url"},
	{ApprovalDecided, textos.EnjambreAgentesEvApprovalDecided, false, "id, state, agent, motive, by, tx, trunk, url"},
	{FreezeCreated, textos.EnjambreAgentesEvFreezeCreated, false, "id, trunk, starts_at, ends_at, reason, url"},
	{FreezeEnded, textos.EnjambreAgentesEvFreezeEnded, false, "id, trunk, starts_at, ends_at, reason, url"},
	{FreezePassRequested, textos.EnjambreAgentesEvFreezePassRequested, false, "id, freeze_id, who, url"},
	{FreezePassDecided, textos.EnjambreAgentesEvFreezePassDecided, false, "id, freeze_id, who, state, expires_at, url"},
	{ReviewRequested, textos.EnjambreAgentesEvReviewRequested, false, "number, tx, title, who, who_kind, subject.kind, subject.key, url"},
	{ReviewRequestRemoved, textos.EnjambreAgentesEvReviewRequestRemoved, false, "number, tx, title, who, who_kind, subject.kind, subject.key, url"},
	{ReviewSubmitted, textos.EnjambreAgentesEvReviewSubmitted, false, "number, tx, title, verdict, version, subject.kind, subject.key, url"},
	{ReviewDismissed, textos.EnjambreAgentesEvReviewDismissed, false, "number, title, version, subject.kind, subject.key, url"},
	{ConcernResolved, textos.EnjambreAgentesEvConcernResolved, false, "tx, subject.kind, subject.key, url"},
	{IssueOpened, textos.EnjambreAgentesEvIssueOpened, false, "number, title, kind, url"},
	{IssueClosed, textos.EnjambreAgentesEvIssueClosed, false, "number, title, reason, url"},
	{IssueReopened, textos.EnjambreAgentesEvIssueReopened, false, "number, title, url"},
	{AssigneeAdded, textos.EnjambreAgentesEvAssigneeAdded, false, "number, tx, title, who, who_kind, subject.kind, subject.key, url"},
	{AssigneeRemoved, textos.EnjambreAgentesEvAssigneeRemoved, false, "number, tx, title, who, subject.kind, subject.key, url"},
	{LabelAdded, textos.EnjambreAgentesEvLabelAdded, false, "number, tx, title, label, subject.kind, subject.key, url"},
	{LabelRemoved, textos.EnjambreAgentesEvLabelRemoved, false, "number, tx, title, label, subject.kind, subject.key, url"},
	{PlanCreated, textos.EnjambreAgentesEvPlanCreated, false, "number, tasks, url"},
	{PlanCompleted, textos.EnjambreAgentesEvPlanCompleted, false, "number, total, url"},
	{IssueTransferred, textos.EnjambreAgentesEvIssueTransferred, false, "number, title, moved_to, moved_number, url"},
	{MilestoneClosed, textos.EnjambreAgentesEvMilestoneClosed, false, "id, title, url"},
	{MilestoneReopened, textos.EnjambreAgentesEvMilestoneReopened, false, "id, title, url"},
	{CommentCreated, textos.EnjambreAgentesEvCommentCreated, false, "subject {kind, key, title}, comment_id, body, url"},
	{CommentEdited, textos.EnjambreAgentesEvCommentEdited, false, "subject.kind, subject.key, comment_id, url"},
	{CommentDeleted, textos.EnjambreAgentesEvCommentDeleted, false, "subject.kind, subject.key, comment_id, url"},
	{DiscussionCreated, textos.EnjambreAgentesEvDiscussionCreated, false, "number, title, category, question, release, subject.kind, subject.key, url"},
	{DiscussionAnswered, textos.EnjambreAgentesEvDiscussionAnswered, false, "number, title, comment_id, subject.kind, subject.key, url"},
	{DiscussionUnanswered, textos.EnjambreAgentesEvDiscussionUnanswered, false, "number, title, subject.kind, subject.key, url"},
	{DiscussionClosed, textos.EnjambreAgentesEvDiscussionClosed, false, "number, title, reason, subject.kind, subject.key, url"},
	{DiscussionReopened, textos.EnjambreAgentesEvDiscussionReopened, false, "number, title, subject.kind, subject.key, url"},
	{ConversationLocked, textos.EnjambreAgentesEvConversationLocked, false, "subject.kind, subject.key, reason, url"},
	{ConversationUnlocked, textos.EnjambreAgentesEvConversationUnlocked, false, "subject.kind, subject.key, url"},
	{InteractionLimited, textos.EnjambreAgentesEvInteractionLimited, false, "limit, until, scope, url"},
	{InteractionLifted, textos.EnjambreAgentesEvInteractionLifted, false, "scope, url"},
	{ContributorNew, textos.EnjambreAgentesEvContributorNew, false, "subject.kind, subject.key, url"},
	{ProposalOpened, textos.EnjambreAgentesEvProposalOpened, false, "number, title, url"},
	{ProposalUpdated, textos.EnjambreAgentesEvProposalUpdated, false, "number, title, url"},
	{ProposalMerged, textos.EnjambreAgentesEvProposalMerged, false, "number, title, tx, url"},
	{ProposalClosed, textos.EnjambreAgentesEvProposalClosed, false, "number, title, reason, url"},
	{ProposalReopened, textos.EnjambreAgentesEvProposalReopened, false, "number, title, url"},
	{ProposalAutoMergeCanceled, textos.EnjambreAgentesEvProposalAutoMergeCanceled, false, "number, title, reason, url"},
	{ReleasePublished, textos.EnjambreAgentesEvReleasePublished, false, "name, tx, discussion, url"},
	{ReleaseEdited, textos.EnjambreAgentesEvReleaseEdited, false, "name, tx, trunk, title, prerelease, changed, url"},
	{ReleaseWithdrawn, textos.EnjambreAgentesEvReleaseWithdrawn, false, "name, tx, trunk, reason, url"},
	{ReleaseRestored, textos.EnjambreAgentesEvReleaseRestored, false, "name, tx, trunk, url"},
	{TrunkCreated, textos.EnjambreAgentesEvTrunkCreated, false, "name, origin, url"},
	{TrunkClosed, textos.EnjambreAgentesEvTrunkClosed, false, "name, grafted_to, reason, url"},
	{MarkerCreated, textos.EnjambreAgentesEvMarkerCreated, false, "name, kind, tx, trunk, reason, url"},
	{MarkerMoved, textos.EnjambreAgentesEvMarkerMoved, false, "name, tx, trunk, reason, url"},
	{MarkerDeleted, textos.EnjambreAgentesEvMarkerDeleted, false, "name, trunk, reason, url"},
	{CheckReported, textos.EnjambreAgentesEvCheckReported, false, "tx, name, state, summary, url"},
	{PackagePublished, textos.EnjambreAgentesEvPackagePublished, false, "name, format, version, tx, url"},
	{PackageRetracted, textos.EnjambreAgentesEvPackageRetracted, false, "name, format, version, url"},
	{TaskFinished, textos.EnjambreAgentesEvTaskFinished, false, "id, task, tx, state, url"},
	{TaskHeld, textos.EnjambreAgentesEvTaskHeld, false, "task, tx, url"},
	{Deployment, textos.EnjambreAgentesEvDeployment, false, "id, environment, action, state, tx, rollback, url"},
	{EnvironmentLocked, textos.EnjambreAgentesEvEnvironmentLocked, false, "environment, reason, url"},
	{EnvironmentUnlocked, textos.EnjambreAgentesEvEnvironmentUnlocked, false, "environment, url"},
	{AnalysisSecurity, textos.EnjambreAgentesEvAnalysisSecurity, false, "tx, count, critical, high, tool, url"},
	{AnalysisRegression, textos.EnjambreAgentesEvAnalysisRegression, false, "tx, what, count, tool, before, after, url"},
	{QuestionAsked, textos.EnjambreAgentesEvQuestionAsked, false, "id, agent, blocked, issue, state, url"},
	{QuestionAnswered, textos.EnjambreAgentesEvQuestionAnswered, false, "id, agent, blocked, issue, state, answered_by, url"},
	{QueueAdded, textos.EnjambreAgentesEvQueueAdded, false, "number, priority, needs, url"},
	{QueueExhausted, textos.EnjambreAgentesEvQueueExhausted, false, "number, agent, tries, max_tries, url"},
	{QueueTaken, textos.EnjambreAgentesEvQueueTaken, false, "number, agent, until, url"},
	{QueueReleased, textos.EnjambreAgentesEvQueueReleased, false, "number, agent, outcome, tries, max_tries, url"},
	{QueueRelayed, textos.EnjambreAgentesEvQueueRelayed, false, "number, agent, tries, max_tries, url"},
	{QueueFailed, textos.EnjambreAgentesEvQueueFailed, false, "number, agent, outcome, tx, tries, max_tries, url"},
	{QueueRemoved, textos.EnjambreAgentesEvQueueRemoved, false, "number, agent, url"},
	{QueueUnmatched, textos.EnjambreAgentesEvQueueUnmatched, false, "number, reason, url"},
	{QueueCapped, textos.EnjambreAgentesEvQueueCapped, false, "number, agent, declared_tokens, max_tokens, minutes, max_minutes, released, url"},
	{QueueDrained, textos.EnjambreAgentesEvQueueDrained, false, "done, exhausted, url"},
	{AgentStopped, textos.EnjambreAgentesEvAgentStopped, false, "agent, reason, tx, url"},
	{AgentResumed, textos.EnjambreAgentesEvAgentResumed, false, "agent, reason, url"},
	{AgentContained, textos.EnjambreAgentesEvAgentContained, false, "agent, url"},
	{AgentErrandRead, textos.EnjambreAgentesEvAgentErrandRead, false, "id, agent, by, url"},
	{AgentStuck, textos.EnjambreAgentesEvAgentStuck, false, "agent, url"},
	{SwarmStalled, textos.EnjambreAgentesEvSwarmStalled, false, "alert, title, detail, since, url"},
	{SwarmRecovered, textos.EnjambreAgentesEvSwarmRecovered, false, "alert, title, since, url"},
	{ProjectVisibility, textos.EnjambreAgentesEvProjectVisibility, false, "from, to, agent, responsible, url"},
	{ProjectArchived, textos.EnjambreAgentesEvProjectArchived, false, "agent, responsible, url"},
	{ProjectReopened, textos.EnjambreAgentesEvProjectReopened, false, "agent, responsible, url"},
	{ProjectRenamed, textos.EnjambreAgentesEvProjectRenamed, false, "from, to, agent, responsible, url"},
	{ProjectForked, textos.EnjambreAgentesEvProjectForked, false, "agent, responsible, url"},
	{ProjectDerived, textos.EnjambreAgentesEvProjectDerived, false, "derived_project, derived_url, agent, responsible, url"},
	{WikiCreated, textos.EnjambreAgentesEvWikiCreated, false, "page, slug, title, agent, responsible, url"},
	{WikiEdited, textos.EnjambreAgentesEvWikiEdited, false, "page, slug, title, agent, responsible, url"},
	{WikiDeleted, textos.EnjambreAgentesEvWikiDeleted, false, "page, agent, responsible, url"},
	{WikiRestored, textos.EnjambreAgentesEvWikiRestored, false, "page, slug, title, agent, responsible, url"},
	{SiteEnabled, textos.EnjambreAgentesEvSiteEnabled, false, "agent, responsible, url"},
	{SiteDisabled, textos.EnjambreAgentesEvSiteDisabled, false, "agent, responsible, url"},
	{ProjectCited, textos.EnjambreAgentesEvProjectCited, false, "kind, key, source_project, source_kind, source_key, source_url, agent, responsible, url"},
	{TokenUsageReported, textos.EnjambreAgentesEvTokenUsageReported, false, "entries, total_tokens, agent, responsible, url"},
	{TokenUsageDeleted, textos.EnjambreAgentesEvTokenUsageDeleted, false, "count, agent, responsible, url"},
}

// Explicit dice si un tipo solo lo recibe quien lo marca: el comodín no lo incluye. Cuenta algo que ve menos gente que el
// resto (fallos de seguridad del código, o las preguntas, la cola y el gasto de tokens de los agentes, que son de los
// miembros), así que un webhook que ya pedía todo no empieza a recibirlo solo.
func Explicit(name string) bool {
	switch name {
	case AnalysisSecurity, AnalysisRegression, QuestionAsked, QuestionAnswered, QueueAdded, QueueExhausted, AgentStopped, SwarmStalled, SwarmRecovered, TokenUsageReported, TokenUsageDeleted,
		QueueTaken, QueueReleased, QueueRelayed, QueueFailed, QueueRemoved, QueueUnmatched, QueueCapped, QueueDrained, AgentResumed, AgentContained,
		TaskFinished, TaskHeld, AgentErrandRead, AgentStuck, WebhookPaused, PushMirrorPaused:
		return true
	}
	return false
}

// NeedsLand dice si para marcar un tipo, cambiar ese webhook o leer sus entregas hace falta además `project.land`. Las
// preguntas no: las ve cualquier miembro, y quien tiene `project.settings` ya lo es.
func NeedsLand(name string) bool { return name == AnalysisSecurity || name == AnalysisRegression }

// ExplicitNote dice en el formulario qué lleva un tipo que hay que marcar.
func ExplicitNote(ctx context.Context, name string) string {
	only := textos.EnjambreAgentesNotaSolo.T(ctx)
	if name == AnalysisSecurity {
		return only + textos.EnjambreAgentesNotaSeguridad.T(ctx)
	}
	if name == AnalysisRegression {
		return only + textos.EnjambreAgentesNotaRegresion.T(ctx)
	}
	if name == TokenUsageReported || name == TokenUsageDeleted {
		return only + textos.EnjambreAgentesNotaGasto.T(ctx)
	}
	if name == QueueAdded {
		return only + textos.EnjambreAgentesNotaColaNueva.T(ctx)
	}
	if name == QueueExhausted {
		return only + textos.EnjambreAgentesNotaColaAgotada.T(ctx)
	}
	switch name {
	case QueueTaken:
		return only + textos.EnjambreAgentesNotaColaTomada.T(ctx)
	case QueueReleased, QueueRelayed, QueueFailed:
		return only + textos.EnjambreAgentesNotaColaSoltada.T(ctx)
	case QueueRemoved:
		return only + textos.EnjambreAgentesNotaColaQuitada.T(ctx)
	case QueueDrained:
		return only + textos.EnjambreAgentesNotaColaVacia.T(ctx)
	case QueueUnmatched:
		return only + textos.EnjambreAgentesNotaColaNadie.T(ctx)
	case QueueCapped:
		return only + textos.EnjambreAgentesNotaColaTope.T(ctx)
	}
	if name == SwarmStalled || name == SwarmRecovered {
		return only + textos.EnjambreAgentesNotaAtasco.T(ctx)
	}
	if name == AgentStopped || name == AgentResumed {
		return only + textos.EnjambreAgentesNotaParada.T(ctx)
	}
	if name == TaskFinished || name == TaskHeld {
		return only + textos.EnjambreAgentesNotaTarea.T(ctx)
	}
	if name == AgentContained {
		return only + textos.EnjambreAgentesNotaContenido.T(ctx)
	}
	if name == AgentErrandRead {
		return only + textos.EnjambreAgentesNotaRecado.T(ctx)
	}
	if name == AgentStuck {
		return only + textos.EnjambreAgentesNotaAtascado.T(ctx)
	}
	if name == WebhookPaused {
		return only + textos.EnjambreAgentesNotaWebhookPausado.T(ctx)
	}
	if name == PushMirrorPaused {
		return only + textos.EnjambreAgentesNotaEspejoPausado.T(ctx)
	}
	return only + textos.EnjambreAgentesNotaPregunta.T(ctx)
}

// KnownType dice si es un tipo de evento (o el comodín).
func KnownType(name string) bool {
	if name == Wildcard || name == Ping {
		return true
	}
	for _, t := range Types {
		if t.Name == name {
			return true
		}
	}
	return false
}

// TypeLabel es el nombre de un tipo en español: el que se guarda en el canal de actividad. La web usa TypeName.
func TypeLabel(name string) string { return TypeName(idioma.Con(context.Background(), "es"), name) }

// TypeName es el nombre que ve la persona, en el idioma de ctx.
func TypeName(ctx context.Context, name string) string {
	switch name {
	case Ping:
		return textos.EnjambreAgentesWhPrueba.T(ctx)
	case DailyReport:
		return textos.EnjambreAgentesWhParteDiario.T(ctx)
	}
	for _, t := range Types {
		if t.Name == name {
			return t.Label.T(ctx)
		}
	}
	return name
}

// ExceptionTypes son los eventos que los formatos de chat reciben por defecto: solo excepciones.
func ExceptionTypes() []string {
	var out []string
	for _, t := range Types {
		if t.Exception {
			out = append(out, t.Name)
		}
	}
	return out
}

// emitted deja fuera los tipos que ya no se emiten: un webhook puede tenerlos guardados de antes.
func emitted(events []string) []string {
	return slices.DeleteFunc(append([]string{}, events...), func(e string) bool { return !KnownType(e) })
}

// Matches dice si un webhook con esa lista de eventos recibe el tipo.
func Matches(events []string, typ string) bool {
	for _, e := range events {
		if e == typ || e == Wildcard && !Explicit(typ) {
			return true
		}
	}
	return false
}

// Envelope es el cuerpo que se entrega (formato json).
type Envelope struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	CreatedAt time.Time      `json:"created_at"`
	Org       string         `json:"org"`
	Project   *ProjectRef    `json:"project,omitempty"`
	Actor     string         `json:"actor,omitempty"`
	Data      map[string]any `json:"data"`
}

// ProjectRef identifica el proyecto del evento.
type ProjectRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Summary es lo que dice un evento en una línea y su detalle, para los formatos de chat.
type Summary struct {
	Title  string
	Detail string
	URL    string
	// Severity: ok (verde), warn (atención) o info; elige el color.
	Severity string
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	}
	return ""
}

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// Summarize resume un evento.
func Summarize(e Envelope) Summary {
	// Va a un canal de chat, sin persona delante: en el idioma de la instalación.
	ctx := idioma.Con(context.Background(), "")
	where := ""
	if e.Project != nil {
		where = e.Org + "/" + e.Project.Slug // dos organizaciones pueden tener proyectos con el mismo nombre visible
	}
	d := e.Data
	s := Summary{URL: str(d, "url"), Severity: "info"}
	switch e.Type {
	case DailyReport:
		summarizeDaily(ctx, &s, where, d)
	case Ping:
		s.Title = textos.EnjambreAgentesWhPruebaTitulo.T(ctx)
		s.Detail = textos.EnjambreAgentesWhPruebaDetalle.T(ctx)
		s.Severity = "ok"
	case LandCreated:
		s.Title = textos.EnjambreAgentesWhEntro.T(ctx, str(d, "tx"), where)
		s.Detail = cut(str(d, "motive"), 300)
		if a := str(d, "agent"); a != "" {
			s.Detail = a + ": " + s.Detail
		}
	case HistoryUploaded:
		s.Title = textos.EnjambreAgentesWhHistoria.T(ctx, where, str(d, "from"), str(d, "to"))
	case VerifyGreen:
		s.Title = textos.EnjambreAgentesWhVerde.T(ctx, where, str(d, "tip"))
		s.Severity = "ok"
	case VerifyRed:
		s.Title = textos.EnjambreAgentesWhRojo.T(ctx, where, str(d, "tip"))
		s.Severity = "warn"
	case IncidentOpened:
		s.Title = textos.EnjambreAgentesWhIncidenteAbierto.T(ctx, where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Detail = cut(str(d, "summary"), 400)
		s.Severity = "warn"
	case IncidentClosed:
		s.Title = textos.EnjambreAgentesWhIncidenteCerrado.T(ctx, where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Severity = "ok"
	case IncidentNoteAdded:
		s.Title = where + ": " + textos.EnjambreAgentesWhNotaPuesta.T(ctx, str(d, "id"))
		s.Detail = whoDid(ctx, e)
	case IncidentNoteDeleted:
		s.Title = where + ": " + textos.EnjambreAgentesWhNotaBorrada.T(ctx, str(d, "id"))
		s.Detail = whoDid(ctx, e)
	case Revert:
		s.Title = textos.EnjambreAgentesWhRevirtio.T(ctx, str(d, "tx"), where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Detail = cut(str(d, "motive")+"\n"+str(d, "summary"), 400)
		s.Severity = "warn"
	case ReviewConcern:
		s.Title = textos.EnjambreAgentesWhReparos.T(ctx, str(d, "by"), str(d, "tx"))
		s.Detail = cut(str(d, "text"), 400)
		s.Severity = "warn"
	case ApprovalPending:
		s.Title = textos.EnjambreAgentesWhEspera.T(ctx, str(d, "id"), where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Detail = cut(str(d, "motive"), 300)
		s.Severity = "warn"
	case ApprovalDecided:
		verb := map[string]string{"landed": textos.EnjambreAgentesWhAprobadoEntro.T(ctx), "approved": textos.EnjambreAgentesWhAprobado.T(ctx), "rejected": textos.EnjambreAgentesWhRechazado.T(ctx), "withdrawn": textos.EnjambreAgentesWhRetirado.T(ctx), "blocked": textos.EnjambreAgentesWhAprobadoNoEntro.T(ctx)}[str(d, "state")]
		if verb == "" {
			verb = textos.EnjambreAgentesWhTieneResultado.T(ctx)
		}
		s.Title = where + ": " + str(d, "id") + " " + verb
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Detail = cut(str(d, "motive"), 300)
		switch str(d, "state") {
		case "landed", "approved":
			s.Severity = "ok"
		case "rejected", "blocked":
			s.Severity = "warn"
		}
	case FreezeCreated:
		s.Title = where + ": " + textos.EnjambreAgentesWhCongelacion.T(ctx, str(d, "starts_at"), str(d, "ends_at"))
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case FreezeEnded:
		s.Title = where + ": " + textos.EnjambreAgentesWhCongelacionQuitada.T(ctx)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += textos.EnjambreAgentesWhTronco.T(ctx, trunk)
		}
		s.Severity = "ok"
	case FreezePassRequested:
		s.Title = where + ": " + textos.EnjambreAgentesWhPasePedido.T(ctx, str(d, "who"))
		s.Severity = "warn"
	case FreezePassDecided:
		who := str(d, "who")
		switch str(d, "state") {
		case congelacion.PassOpened:
			s.Title, s.Severity = where+": "+textos.EnjambreAgentesWhPaseAbierto.T(ctx, who), "warn"
		case congelacion.PassApproved:
			s.Title, s.Severity = where+": "+textos.EnjambreAgentesWhPaseAprobado.T(ctx, who), "warn"
		case congelacion.PassRejected:
			s.Title = where + ": " + textos.EnjambreAgentesWhPaseNegado.T(ctx, who)
		default:
			s.Title = where + ": " + textos.EnjambreAgentesWhPaseRetirado.T(ctx, who)
		}
	case IssueOpened:
		s.Title = textos.EnjambreAgentesWhIssueAbierto.T(ctx, str(d, "number"), str(d, "title"))
	case IssueClosed:
		s.Title = textos.EnjambreAgentesWhIssueCerrado.T(ctx, str(d, "number"), str(d, "title"))
		s.Severity = "ok"
	case IssueReopened:
		s.Title = textos.EnjambreAgentesWhIssueReabierto.T(ctx, str(d, "number"), str(d, "title"))
	case PlanCreated:
		s.Title = where + ": " + textos.EnjambreAgentesWhPlanCreado.T(ctx, str(d, "number"))
		if tasks, ok := d["tasks"].([]any); ok {
			s.Title += textos.EnjambreAgentesWhPlanTareas.T(ctx, len(tasks))
		}
	case PlanCompleted:
		s.Title = where + ": " + textos.EnjambreAgentesWhPlanCerrado.T(ctx, str(d, "total"), str(d, "number"))
		s.Severity = "ok"
	case IssueTransferred:
		s.Title = textos.EnjambreAgentesWhTrasladadoFuera.T(ctx, str(d, "number"), where)
		if to := str(d, "moved_to"); to != "" {
			s.Title = textos.EnjambreAgentesWhTrasladadoA.T(ctx, str(d, "number"), where, to+"#"+str(d, "moved_number"))
		}
	case MilestoneClosed:
		s.Title = where + ": " + textos.EnjambreAgentesWhHitoCerrado.T(ctx, str(d, "title"))
		s.Severity = "ok"
	case MilestoneReopened:
		s.Title = where + ": " + textos.EnjambreAgentesWhHitoReabierto.T(ctx, str(d, "title"))
	case DiscussionCreated:
		s.Title = textos.EnjambreAgentesWhDiscusionAbierta.T(ctx, str(d, "number"), str(d, "title"))
	case DiscussionAnswered:
		s.Title = textos.EnjambreAgentesWhDiscusionRespondida.T(ctx, str(d, "number"), str(d, "title"))
		s.Severity = "ok"
	case DiscussionUnanswered:
		s.Title = textos.EnjambreAgentesWhDiscusionSinRespuesta.T(ctx, str(d, "number"), str(d, "title"))
	case DiscussionClosed:
		s.Title = textos.EnjambreAgentesWhDiscusionCerrada.T(ctx, str(d, "number"), str(d, "title"))
	case DiscussionReopened:
		s.Title = textos.EnjambreAgentesWhDiscusionReabierta.T(ctx, str(d, "number"), str(d, "title"))
	case ConversationLocked:
		s.Title = where + ": " + textos.EnjambreAgentesWhBloqueada.T(ctx, subjectRef(ctx, d))
		s.Severity = "warn"
	case ConversationUnlocked:
		s.Title = where + ": " + textos.EnjambreAgentesWhDesbloqueada.T(ctx, subjectRef(ctx, d))
	case InteractionLimited:
		s.Title = where + ": " + textos.EnjambreAgentesWhLimitePuesto.T(ctx)
		if until := str(d, "until"); until != "" {
			s.Detail = textos.EnjambreAgentesWhHasta.T(ctx, until)
		}
		s.Severity = "warn"
	case InteractionLifted:
		s.Title = where + ": " + textos.EnjambreAgentesWhLimiteQuitado.T(ctx)
	case ContributorNew:
		who := e.Actor
		if who == "" {
			who = textos.EnjambreAgentesWhAlguien.T(ctx)
		}
		s.Title = where + ": " + textos.EnjambreAgentesWhPrimeraVez.T(ctx, who)
		s.Detail = textos.EnjambreAgentesWhEmpezo.T(ctx, subjectRef(ctx, d))
	case ReviewRequested:
		s.Title = where + ": " + textos.EnjambreAgentesWhPidieronRevisar.T(ctx, str(d, "who"), subjectRef(ctx, d))
	case ReviewRequestRemoved:
		s.Title = where + ": " + textos.EnjambreAgentesWhYaNoRevisa.T(ctx, str(d, "who"), subjectRef(ctx, d))
	case ReviewSubmitted:
		verb := map[string]string{"ok": textos.EnjambreAgentesWhVistoBueno.T(ctx), "approve": textos.EnjambreAgentesWhAprobo.T(ctx), "request_changes": textos.EnjambreAgentesWhPidioCambios.T(ctx), "comment": textos.EnjambreAgentesWhComento.T(ctx)}[str(d, "verdict")]
		if verb == "" {
			verb = textos.EnjambreAgentesWhReviso.T(ctx)
		}
		who := e.Actor
		if who == "" {
			who = textos.EnjambreAgentesWhAlguien.T(ctx)
		}
		s.Title = where + ": " + who + " " + verb + " " + subjectRef(ctx, d)
		if str(d, "verdict") == "request_changes" {
			s.Severity = "warn"
		}
	case ReviewDismissed:
		s.Title = where + ": " + textos.EnjambreAgentesWhVeredictoRetirado.T(ctx, subjectRef(ctx, d))
	case ConcernResolved:
		s.Title = where + ": " + textos.EnjambreAgentesWhReparoResuelto.T(ctx, subjectRef(ctx, d))
		s.Severity = "ok"
	case AssigneeAdded:
		s.Title = where + ": " + textos.EnjambreAgentesWhAsignaron.T(ctx, str(d, "who"), subjectRef(ctx, d))
	case AssigneeRemoved:
		s.Title = where + ": " + textos.EnjambreAgentesWhDesasignaron.T(ctx, str(d, "who"), subjectRef(ctx, d))
	case LabelAdded:
		s.Title = where + ": " + textos.EnjambreAgentesWhEtiquetaPuesta.T(ctx, str(d, "label"), subjectRef(ctx, d))
	case LabelRemoved:
		s.Title = where + ": " + textos.EnjambreAgentesWhEtiquetaQuitada.T(ctx, str(d, "label"), subjectRef(ctx, d))
	case CommentCreated:
		who := e.Actor
		if who == "" {
			who = textos.EnjambreAgentesWhAlguien.T(ctx)
		}
		s.Title = textos.EnjambreAgentesWhComentario.T(ctx, who)
		if sub, ok := d["subject"].(map[string]any); ok {
			if t := str(sub, "title"); t != "" {
				s.Title += textos.EnjambreAgentesWhEn.T(ctx, t)
			}
		}
		s.Detail = cut(str(d, "body"), 400)
	case CommentEdited:
		s.Title = where + ": " + textos.EnjambreAgentesWhComentarioEditado.T(ctx, subjectRef(ctx, d))
	case CommentDeleted:
		s.Title = where + ": " + textos.EnjambreAgentesWhComentarioBorrado.T(ctx, subjectRef(ctx, d))
	case ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened:
		line := map[string]idioma.Con2[string, string]{ProposalOpened: textos.EnjambreAgentesWhPropuestaAbierta, ProposalUpdated: textos.EnjambreAgentesWhPropuestaActualizada,
			ProposalMerged: textos.EnjambreAgentesWhPropuestaUnida, ProposalClosed: textos.EnjambreAgentesWhPropuestaCerrada, ProposalReopened: textos.EnjambreAgentesWhPropuestaReabierta}[e.Type]
		s.Title = line.T(ctx, str(d, "number"), str(d, "title"))
		if e.Type == ProposalMerged {
			s.Severity = "ok"
		}
	case ProposalAutoMergeCanceled:
		s.Title = textos.EnjambreAgentesWhUnionCancelada.T(ctx, str(d, "number"), str(d, "title"))
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case ReleasePublished:
		s.Title = textos.EnjambreAgentesWhVersionPublicada.T(ctx, str(d, "name"), where)
		if n := str(d, "discussion"); n != "" {
			s.Detail = textos.EnjambreAgentesWhVersionConversa.T(ctx, n)
		}
		s.Severity = "ok"
	case ReleaseEdited:
		s.Title = textos.EnjambreAgentesWhVersionEditada.T(ctx, str(d, "name"), where)
	case ReleaseWithdrawn:
		s.Title = textos.EnjambreAgentesWhVersionRetirada.T(ctx, str(d, "name"), where)
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case ReleaseRestored:
		s.Title = textos.EnjambreAgentesWhVersionVuelve.T(ctx, str(d, "name"), where)
		s.Severity = "ok"
	case TrunkLand:
		s.Title = textos.EnjambreAgentesWhTroncoEntro.T(ctx, str(d, "trunk"), str(d, "tx"), where)
		s.Detail = cut(str(d, "motive"), 300)
		if a := str(d, "agent"); a != "" {
			s.Detail = a + ": " + s.Detail
		}
	case TrunkGreen:
		s.Title = textos.EnjambreAgentesWhTroncoVerde.T(ctx, where, str(d, "trunk"), str(d, "tip"))
		s.Severity = "ok"
	case TrunkRed:
		s.Title = textos.EnjambreAgentesWhTroncoRojo.T(ctx, where, str(d, "trunk"), str(d, "tip"))
		s.Severity = "warn"
	case TrunkCreated:
		s.Title = textos.EnjambreAgentesWhTroncoCreado.T(ctx, str(d, "name"), where)
	case TrunkClosed:
		s.Title = textos.EnjambreAgentesWhTroncoCerrado.T(ctx, str(d, "name"), where)
		s.Detail = cut(str(d, "reason"), 300)
	case MarkerCreated, MarkerMoved, MarkerDeleted:
		line := map[string]idioma.Con2[string, string]{MarkerCreated: textos.EnjambreAgentesWhMarcadorCreado, MarkerMoved: textos.EnjambreAgentesWhMarcadorMovido, MarkerDeleted: textos.EnjambreAgentesWhMarcadorBorrado}[e.Type]
		s.Title = line.T(ctx, str(d, "name"), where)
		if e.Type != MarkerDeleted {
			s.Title += textos.EnjambreAgentesWhApuntaA.T(ctx, str(d, "tx"))
			if t := str(d, "trunk"); t != "" {
				s.Title += textos.EnjambreAgentesWhDeTronco.T(ctx, t)
			}
		}
		s.Detail = cut(str(d, "reason"), 300)
	case PackagePublished:
		s.Title = textos.EnjambreAgentesWhPaquetePublicado.T(ctx, str(d, "name"), str(d, "version"), where)
		s.Severity = "ok"
	case PackageRetracted:
		s.Title = textos.EnjambreAgentesWhPaqueteRetirado.T(ctx, str(d, "name"), str(d, "version"))
		s.Severity = "warn"
	case CheckReported:
		state := str(d, "state")
		s.Title = textos.EnjambreAgentesWhCheck.T(ctx, str(d, "name"), map[string]string{"pending": textos.EnjambreAgentesWhCheckPendiente.T(ctx), "success": textos.EnjambreAgentesWhCheckPaso.T(ctx), "failure": textos.EnjambreAgentesWhCheckFallo.T(ctx), "error": textos.EnjambreAgentesWhCheckError.T(ctx)}[state], str(d, "tx"))
		s.Detail = cut(str(d, "summary"), 300)
		switch state {
		case "success":
			s.Severity = "ok"
		case "failure", "error":
			s.Severity = "warn"
		}
	case TaskFinished:
		s.Title = where + ": " + taskOutcome(d)
		switch str(d, "state") {
		case "ok":
			s.Severity = "ok"
		case "failed", "expired", "lost":
			s.Severity = "warn"
		}
	case TaskHeld:
		s.Title = where + ": " + textos.EnjambreAgentesWhTareaEspera.T(ctx, str(d, "task"))
		s.Severity = "warn"
	case Deployment:
		summarizeDeployment(&s, d, where)
	case EnvironmentLocked:
		s.Title = where + ": " + textos.EnjambreAgentesWhEntornoBloqueado.T(ctx, str(d, "environment"))
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case EnvironmentUnlocked:
		s.Title = where + ": " + textos.EnjambreAgentesWhEntornoDesbloqueado.T(ctx, str(d, "environment"))
		s.Severity = "ok"
	case AnalysisSecurity:
		s.Title = textos.EnjambreAgentesWhSeguridad.T(ctx, where)
		s.Detail = textos.EnjambreAgentesWhSeguridadTotal.T(ctx, str(d, "tx"), str(d, "count")) + " " + textos.EnjambreAgentesWhSeguridadDetalle.T(ctx, str(d, "critical"), str(d, "high"), str(d, "tool"))
		s.Severity = "warn"
	case AnalysisRegression:
		if str(d, "what") == "coverage" {
			s.Title = textos.EnjambreAgentesWhCobertura.T(ctx, where)
			s.Detail = textos.EnjambreAgentesWhCoberturaDeA.T(ctx, str(d, "tx"), str(d, "before"), str(d, "after")) + textos.EnjambreAgentesWhSegun.T(ctx, str(d, "tool"))
		} else {
			s.Title = textos.EnjambreAgentesWhErrores.T(ctx, where)
			s.Detail = textos.EnjambreAgentesWhErroresDetalle.T(ctx, str(d, "tx"), str(d, "count"), str(d, "tool"))
		}
		s.Severity = "warn"
	case QuestionAsked:
		s.Title = where + ": " + textos.EnjambreAgentesWhPregunto.T(ctx, str(d, "agent"))
		if d["blocked"] == true {
			s.Title += textos.EnjambreAgentesWhYParado.T(ctx)
			s.Severity = "warn"
		}
	case QuestionAnswered:
		s.Title = where + ": " + textos.EnjambreAgentesWhRespondieron.T(ctx, str(d, "agent"))
		if by := str(d, "answered_by"); by != "" {
			s.Title = where + ": " + textos.EnjambreAgentesWhRespondioA.T(ctx, by, str(d, "agent"))
		}
		s.Severity = "ok"
	case QueueAdded:
		priority := str(d, "priority")
		switch priority {
		case "alta": // idioma: no
			priority = textos.EnjambreAgentesWhPrioridadAlta.T(ctx)
		case "baja": // idioma: no
			priority = textos.EnjambreAgentesWhPrioridadBaja.T(ctx)
		}
		s.Title = where + ": " + textos.EnjambreAgentesWhColaNueva.T(ctx, str(d, "number"), priority)
	case QueueExhausted:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaAgotada.T(ctx, str(d, "number"), str(d, "tries"), str(d, "max_tries"))
		s.Severity = "warn"
	case QueueTaken:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaTomo.T(ctx, str(d, "agent"), str(d, "number"))
	case QueueReleased:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaSolto.T(ctx, str(d, "agent"), str(d, "number"))
		if str(d, "outcome") == OutcomeTakenBack {
			s.Title = where + ": " + textos.EnjambreAgentesWhColaLeQuitaron.T(ctx, str(d, "number"), str(d, "agent"))
		}
	case QueueRelayed:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaRelevo.T(ctx, str(d, "agent"), str(d, "number"))
	case QueueFailed:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaCaduco.T(ctx, str(d, "number"), str(d, "agent"))
		if str(d, "outcome") == OutcomeReverted {
			s.Title = where + ": " + textos.EnjambreAgentesWhColaRevertida.T(ctx, str(d, "number"), str(d, "tx"), str(d, "agent"))
		}
		s.Severity = "warn"
	case QueueRemoved:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaSalio.T(ctx, str(d, "number"))
	case QueueUnmatched:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaNadie.T(ctx, str(d, "number"))
		s.Detail = textos.EnjambreAgentesWhColaNingunoSirve.T(ctx)
		if str(d, "reason") == issues.ReasonNobodyAsked {
			s.Detail = textos.EnjambreAgentesWhColaNadiePidio.T(ctx)
		}
		s.Severity = "warn"
	case QueueDrained:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaSinTareas.T(ctx)
		s.Detail = textos.EnjambreAgentesWhColaCifras.T(ctx, str(d, "done"), str(d, "exhausted"))
		s.Severity = "ok"
		if str(d, "exhausted") != "0" {
			s.Severity = "warn"
		}
	case QueueCapped:
		s.Title = where + ": " + textos.EnjambreAgentesWhColaTope.T(ctx, str(d, "number"))
		s.Detail = textos.EnjambreAgentesWhColaTopeDetalle.T(ctx)
		if d["released"] == true {
			s.Detail = textos.EnjambreAgentesWhColaTopeQuitada.T(ctx)
		}
		s.Severity = "warn"
	case SwarmStalled:
		s.Title = where + ": " + str(d, "title")
		s.Detail = cut(str(d, "detail"), 400)
		s.Severity = "warn"
	case WebhookPaused:
		s.Title = where + ": " + textos.EnjambreAgentesWhWebhookPausado.T(ctx)
		switch str(d, "reason") {
		case PausedGone:
			s.Detail = textos.EnjambreAgentesWhDestinoNoExiste.T(ctx)
		case PausedAddress:
			s.Detail = textos.EnjambreAgentesWhDireccionNoVale.T(ctx)
		default:
			s.Detail = textos.EnjambreAgentesWhFallaron.T(ctx, str(d, "failures"))
		}
		s.Detail += textos.EnjambreAgentesWhSeEnciende.T(ctx)
		s.Severity = "warn"
	case PushMirrorPaused:
		s.Title = where + ": " + textos.EnjambreAgentesWhEspejoPausado.T(ctx)
		s.Detail = textos.EnjambreAgentesWhEspejoMotivo.T(ctx)
		s.Severity = "warn"
	case SwarmRecovered:
		s.Title = where + ": " + textos.EnjambreAgentesWhDestrabo.T(ctx, str(d, "title"))
		s.Severity = "ok"
	case AgentStopped:
		who := str(d, "agent")
		if who == "" {
			who = textos.EnjambreAgentesWhLosAgentes.T(ctx)
			s.Title = where + ": " + textos.EnjambreAgentesWhQuedaronParados.T(ctx, who)
		} else {
			s.Title = where + ": " + textos.EnjambreAgentesWhQuedoParado.T(ctx, who)
		}
		switch str(d, "reason") {
		case StopPerHour:
			s.Title += textos.EnjambreAgentesWhPorCambiosHora.T(ctx)
		case StopMaxFiles:
			s.Title += textos.EnjambreAgentesWhPorArchivos.T(ctx)
			s.Detail = textos.EnjambreAgentesWhElCambio.T(ctx, str(d, "tx"))
		case StopBudget:
			s.Title += textos.EnjambreAgentesWhPorPresupuesto.T(ctx)
		case StopOffHours:
			s.Title += textos.EnjambreAgentesWhPorHorario.T(ctx)
		case StopReverts:
			s.Title = where + ": " + textos.EnjambreAgentesWhReversionesUno.T(ctx)
			if a := str(d, "agent"); a != "" {
				s.Title = where + ": " + textos.EnjambreAgentesWhReversionesA.T(ctx, a)
			}
		case StopHalted:
			s.Title += textos.EnjambreAgentesWhLoParo.T(ctx)
			if str(d, "agent") == "" {
				s.Title = where + ": " + textos.EnjambreAgentesWhParoEnjambre.T(ctx)
			}
		case StopPaused:
			s.Title = where + ": " + textos.EnjambreAgentesWhEnPausa.T(ctx, who)
		}
		s.Severity = "warn"
	case AgentResumed:
		who := str(d, "agent")
		if who == "" {
			who = textos.EnjambreAgentesWhElEnjambre.T(ctx)
		}
		s.Title = where + ": " + textos.EnjambreAgentesWhVuelveActuar.T(ctx, who)
		s.Severity = "ok"
	case AgentContained:
		s.Title = where + ": " + textos.EnjambreAgentesWhContuvo.T(ctx, str(d, "agent"))
		s.Severity = "warn"
	case AgentStuck:
		s.Title = where + ": " + textos.EnjambreAgentesWhAtascado.T(ctx, str(d, "agent"))
		s.Severity = "warn"
	case AgentErrandRead:
		s.Title = where + ": " + textos.EnjambreAgentesWhLeyoRecado.T(ctx, str(d, "agent"), str(d, "by"))
		s.Severity = "ok"
	case ProjectVisibility, ProjectArchived, ProjectReopened, ProjectRenamed, ProjectForked, SiteEnabled, SiteDisabled:
		s.Title = where + ": " + hechos.Title(e.Type, d)
		s.Detail = whoDid(ctx, e)
	case ProjectDerived:
		s.Title = where + ": " + textos.EnjambreAgentesWhDerivaron.T(ctx, str(d, "derived_project"))
		s.Detail = whoDid(ctx, e)
	case WikiCreated, WikiEdited, WikiDeleted, WikiRestored:
		line := map[string]idioma.Texto{WikiCreated: textos.EnjambreAgentesWhWikiCreada, WikiEdited: textos.EnjambreAgentesWhWikiEditada, WikiDeleted: textos.EnjambreAgentesWhWikiBorrada, WikiRestored: textos.EnjambreAgentesWhWikiRecuperada}[e.Type]
		s.Title = where + ": " + line.T(ctx)
		if t := str(d, "title"); t != "" {
			s.Title += textos.EnjambreAgentesWhWikiTitulo.T(ctx, t)
		}
		s.Detail = whoDid(ctx, e)
	case ProjectCited:
		mark := "#"
		if str(d, "source_kind") == "land" {
			mark = "@"
		}
		s.Title = where + ": " + textos.EnjambreAgentesWhCitan.T(ctx, str(d, "source_project")+mark+str(d, "source_key"))
		s.Detail = whoDid(ctx, e)
	case TokenUsageReported:
		s.Title = where + ": " + textos.EnjambreAgentesWhTokens.T(ctx, str(d, "total_tokens"))
		s.Detail = whoDid(ctx, e)
	case TokenUsageDeleted:
		s.Title = where + ": " + textos.EnjambreAgentesWhGastoBorrado.T(ctx)
		s.Detail = whoDid(ctx, e)
	default:
		s.Title = textos.EnjambreAgentesWhOtro.T(ctx, e.Type, where)
	}
	return s
}

// subjectRef nombra el sujeto de una conversación sin su título.
func subjectRef(ctx context.Context, d map[string]any) string {
	sub, _ := d["subject"].(map[string]any)
	if sub == nil {
		return textos.EnjambreAgentesWhAlgo.T(ctx)
	}
	switch kind, key := str(sub, "kind"), str(sub, "key"); kind {
	case "issue":
		return "issue #" + key
	case "proposal":
		return textos.EnjambreAgentesWhLaPropuesta.T(ctx, key)
	case "discussion":
		return textos.EnjambreAgentesWhLaDiscusion.T(ctx, key)
	case "land":
		return "@" + key
	default:
		return kind + " " + key
	}
}

// whoDid dice quién lo hizo y, si fue un agente, quién responde por él.
func whoDid(ctx context.Context, e Envelope) string {
	if e.Actor == "" {
		return ""
	}
	out := textos.EnjambreAgentesWhLoHizo.T(ctx, e.Actor)
	if r := str(e.Data, "responsible"); r != "" {
		out += textos.EnjambreAgentesWhResponde.T(ctx, r)
	}
	return out
}
