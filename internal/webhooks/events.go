// Package webhooks entrega los eventos de jighub a direcciones externas: por proyecto o por organización, firmados con
// HMAC-SHA256 y marca de tiempo, con reintentos de retroceso exponencial (River), historial de entregas y pausa automática
// tras fallos. También da formato Slack, Discord, Teams y Telegram a los mismos eventos. Guía: docs/WEBHOOKS.md.
//
// De dónde salen los eventos: del Hub de notificaciones (`events` de jig vistos por el Watcher: land, incidente, reversión,
// reparo, aprobación), de las corridas del verificador (verde y rojo), y de la conversación (issues, comentarios,
// propuestas) por el gancho de conv. Quien emite no decide a quién llega: lo decide la lista de eventos de cada webhook.
package webhooks

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"jighub/internal/congelacion"
	"jighub/internal/hechos"
	"jighub/internal/issues"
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
	BoardPublished    = hechos.BoardPublished
	BoardUnpublished  = hechos.BoardUnpublished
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
	Label string
	// Exception marca lo que va en la selección por defecto de los formatos de chat: lo que pide atención humana.
	Exception bool
	// Data lista los campos de `data` (para la referencia de la API).
	Data string
}

// Types lista los tipos en el orden en que se muestran.
var Types = []Type{
	{LandCreated, "Entró un land", false, "tx, agent, motive, task, url"},
	{HistoryUploaded, "Se subió historia de git", false, "from, to, url"},
	{TrunkLand, "Entró un cambio en un tronco de versión", false, "trunk, tx, agent, motive, task, url"},
	{TrunkGreen, "Un tronco de versión está en verde", false, "trunk, tip, scope, duration_ms, url"},
	{TrunkRed, "Un tronco de versión quedó en rojo", true, "trunk, tip, scope, duration_ms, url"},
	{VerifyGreen, "El tronco volvió a verde", false, "tip, scope, duration_ms, url"},
	{VerifyRed, "El tronco quedó en rojo", true, "tip, scope, duration_ms, url"},
	{IncidentOpened, "Se abrió un incidente", true, "id, trunk, summary, tests, suspects, url"},
	{IncidentClosed, "Se cerró el incidente", true, "id, trunk, url"},
	{IncidentNoteAdded, "Se anotó algo en un incidente", false, "id, note_id, trunk, agent, responsible, url"},
	{IncidentNoteDeleted, "Se borró una nota de un incidente", false, "id, note_id, trunk, agent, responsible, url"},
	{WebhookPaused, "Un webhook se pausó por fallos", false, "id, reason, failures, url"},
	{PushMirrorPaused, "Se pausó el envío a un git externo", false, "reason, url"},
	{Revert, "El servidor revirtió un cambio", true, "tx, revert_tx, trunk, agent, motive, summary, url"},
	{ReviewConcern, "Reparos de revisión", true, "tx, by, text, url"},
	{ApprovalPending, "Aprobación de zona pendiente", true, "id, agent, motive, trunk, url"},
	{ApprovalDecided, "Una aprobación tiene resultado", false, "id, state, agent, motive, by, tx, trunk, url"},
	{FreezeCreated, "Se puso una congelación", false, "id, trunk, starts_at, ends_at, reason, url"},
	{FreezeEnded, "Se quitó una congelación", false, "id, trunk, starts_at, ends_at, reason, url"},
	{FreezePassRequested, "Se pidió un pase para una congelación", false, "id, freeze_id, who, url"},
	{FreezePassDecided, "Se abrió, negó o retiró un pase de congelación", false, "id, freeze_id, who, state, expires_at, url"},
	{ReviewRequested, "Se pidió una revisión", false, "number, tx, title, who, who_kind, subject.kind, subject.key, url"},
	{ReviewRequestRemoved, "Se quitó una petición de revisión", false, "number, tx, title, who, who_kind, subject.kind, subject.key, url"},
	{ReviewSubmitted, "Se dio una revisión", false, "number, tx, title, verdict, version, subject.kind, subject.key, url"},
	{ReviewDismissed, "Se retiró o descartó un veredicto", false, "number, title, version, subject.kind, subject.key, url"},
	{ConcernResolved, "Se resolvió un reparo", false, "tx, subject.kind, subject.key, url"},
	{IssueOpened, "Se abrió un issue", false, "number, title, kind, url"},
	{IssueClosed, "Se cerró un issue", false, "number, title, reason, url"},
	{IssueReopened, "Se reabrió un issue", false, "number, title, url"},
	{AssigneeAdded, "Se asignó a alguien", false, "number, tx, title, who, who_kind, subject.kind, subject.key, url"},
	{AssigneeRemoved, "Se quitó un asignado", false, "number, tx, title, who, subject.kind, subject.key, url"},
	{LabelAdded, "Se puso una etiqueta", false, "number, tx, title, label, subject.kind, subject.key, url"},
	{LabelRemoved, "Se quitó una etiqueta", false, "number, tx, title, label, subject.kind, subject.key, url"},
	{PlanCreated, "Se creó un plan", false, "number, tasks, url"},
	{PlanCompleted, "Se cerraron todas las tareas de un plan", false, "number, total, url"},
	{IssueTransferred, "Se trasladó un issue", false, "number, title, moved_to, moved_number, url"},
	{MilestoneClosed, "Se cerró un hito", false, "id, title, url"},
	{MilestoneReopened, "Se reabrió un hito", false, "id, title, url"},
	{CommentCreated, "Comentario nuevo", false, "subject {kind, key, title}, comment_id, body, url"},
	{CommentEdited, "Se editó un comentario", false, "subject.kind, subject.key, comment_id, url"},
	{CommentDeleted, "Se borró un comentario", false, "subject.kind, subject.key, comment_id, url"},
	{DiscussionCreated, "Se abrió una discusión", false, "number, title, category, question, release, subject.kind, subject.key, url"},
	{DiscussionAnswered, "Se marcó la respuesta de una pregunta", false, "number, title, comment_id, subject.kind, subject.key, url"},
	{DiscussionUnanswered, "Se quitó la respuesta de una pregunta", false, "number, title, subject.kind, subject.key, url"},
	{DiscussionClosed, "Se cerró una discusión", false, "number, title, reason, subject.kind, subject.key, url"},
	{DiscussionReopened, "Se reabrió una discusión", false, "number, title, subject.kind, subject.key, url"},
	{ConversationLocked, "Se bloqueó una conversación", false, "subject.kind, subject.key, reason, url"},
	{ConversationUnlocked, "Se desbloqueó una conversación", false, "subject.kind, subject.key, url"},
	{InteractionLimited, "Se limitó quién puede participar", false, "limit, until, scope, url"},
	{InteractionLifted, "Se quitó el límite de participación", false, "scope, url"},
	{ContributorNew, "Alguien contribuye por primera vez", false, "subject.kind, subject.key, url"},
	{ProposalOpened, "Se abrió una propuesta", false, "number, title, url"},
	{ProposalUpdated, "Se actualizó una propuesta", false, "number, title, url"},
	{ProposalMerged, "Se unió una propuesta", false, "number, title, tx, url"},
	{ProposalClosed, "Se cerró una propuesta", false, "number, title, reason, url"},
	{ProposalReopened, "Se reabrió una propuesta", false, "number, title, url"},
	{ProposalAutoMergeCanceled, "Se canceló una unión automática", false, "number, title, reason, url"},
	{ReleasePublished, "Se publicó una versión", false, "name, tx, discussion, url"},
	{ReleaseEdited, "Se editó una versión", false, "name, tx, trunk, title, prerelease, changed, url"},
	{ReleaseWithdrawn, "Se retiró una versión", false, "name, tx, trunk, reason, url"},
	{ReleaseRestored, "Se volvió a ofrecer una versión", false, "name, tx, trunk, url"},
	{TrunkCreated, "Se creó un tronco", false, "name, origin, url"},
	{TrunkClosed, "Se cerró un tronco", false, "name, grafted_to, reason, url"},
	{MarkerCreated, "Se creó un marcador", false, "name, kind, tx, trunk, reason, url"},
	{MarkerMoved, "Se movió un marcador", false, "name, tx, trunk, reason, url"},
	{MarkerDeleted, "Se borró un marcador", false, "name, trunk, reason, url"},
	{CheckReported, "Una CI reportó un check", false, "tx, name, state, summary, url"},
	{PackagePublished, "Se publicó un paquete", false, "name, format, version, tx, url"},
	{PackageRetracted, "Se retiró una versión de un paquete", false, "name, format, version, url"},
	{TaskFinished, "Acabó una tarea en runners", false, "id, task, tx, state, url"},
	{TaskHeld, "Una tarea en runners espera aprobación", false, "task, tx, url"},
	{Deployment, "Se pidió o cambió un despliegue", false, "id, environment, action, state, tx, rollback, url"},
	{EnvironmentLocked, "Se bloqueó un entorno", false, "environment, reason, url"},
	{EnvironmentUnlocked, "Se desbloqueó un entorno", false, "environment, url"},
	{AnalysisSecurity, "Resultados de seguridad graves nuevos", false, "tx, count, critical, high, tool, url"},
	{AnalysisRegression, "Baja la cobertura o hay errores nuevos", false, "tx, what, count, tool, before, after, url"},
	{QuestionAsked, "Pregunta de un agente", false, "id, agent, blocked, issue, state, url"},
	{QuestionAnswered, "Respuesta a la pregunta de un agente", false, "id, agent, blocked, issue, state, answered_by, url"},
	{QueueAdded, "Trabajo nuevo en la cola de agentes", false, "number, priority, needs, url"},
	{QueueExhausted, "Un issue agotó sus intentos en la cola", false, "number, agent, tries, max_tries, url"},
	{QueueTaken, "Un agente tomó una tarea de la cola", false, "number, agent, until, url"},
	{QueueReleased, "Se soltó una tarea de la cola", false, "number, agent, outcome, tries, max_tries, url"},
	{QueueRelayed, "Una tarea de la cola quedó de relevo", false, "number, agent, tries, max_tries, url"},
	{QueueFailed, "Falló una tarea de la cola", false, "number, agent, outcome, tx, tries, max_tries, url"},
	{QueueRemoved, "Salió una tarea de la cola", false, "number, agent, url"},
	{QueueUnmatched, "Ningún agente puede tomar una tarea", false, "number, reason, url"},
	{QueueCapped, "Una tarea llegó a su tope", false, "number, agent, declared_tokens, max_tokens, minutes, max_minutes, released, url"},
	{QueueDrained, "La cola quedó sin tareas", false, "done, exhausted, url"},
	{AgentStopped, "Un agente quedó parado", false, "agent, reason, tx, url"},
	{AgentResumed, "Un agente vuelve a poder actuar", false, "agent, reason, url"},
	{AgentContained, "Se contuvo a un agente", false, "agent, url"},
	{AgentErrandRead, "Un agente leyó un recado", false, "id, agent, by, url"},
	{AgentStuck, "Un agente dice que está atascado", false, "agent, url"},
	{SwarmStalled, "El enjambre se atascó", false, "alert, title, detail, since, url"},
	{SwarmRecovered, "El enjambre se destrabó", false, "alert, title, since, url"},
	{ProjectVisibility, "Cambió quién ve el proyecto", false, "from, to, agent, responsible, url"},
	{ProjectArchived, "Se archivó el proyecto", false, "agent, responsible, url"},
	{ProjectReopened, "Se reabrió el proyecto", false, "agent, responsible, url"},
	{ProjectRenamed, "El proyecto cambió de dirección", false, "from, to, agent, responsible, url"},
	{ProjectForked, "Nació un proyecto derivado", false, "agent, responsible, url"},
	{ProjectDerived, "Lo derivaron en un proyecto público", false, "derived_project, derived_url, agent, responsible, url"},
	{WikiCreated, "Se creó una página de la wiki", false, "page, slug, title, agent, responsible, url"},
	{WikiEdited, "Se editó una página de la wiki", false, "page, slug, title, agent, responsible, url"},
	{WikiDeleted, "Se borró una página de la wiki", false, "page, agent, responsible, url"},
	{WikiRestored, "Se recuperó una página de la wiki", false, "page, slug, title, agent, responsible, url"},
	{SiteEnabled, "Se encendió el sitio web", false, "agent, responsible, url"},
	{SiteDisabled, "Se apagó el sitio web", false, "agent, responsible, url"},
	{BoardPublished, "Se hizo público un tablero", false, "number, agent, responsible, url"},
	{BoardUnpublished, "Un tablero dejó de ser público", false, "number, agent, responsible, url"},
	{ProjectCited, "Lo citan desde un proyecto público", false, "kind, key, source_project, source_kind, source_key, source_url, agent, responsible, url"},
	{TokenUsageReported, "Se anotó gasto de tokens", false, "entries, total_tokens, agent, responsible, url"},
	{TokenUsageDeleted, "Se borró gasto de tokens", false, "count, agent, responsible, url"},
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
func ExplicitNote(name string) string {
	const only = "Solo si se marca: «Todos los eventos» no lo incluye. "
	if name == AnalysisSecurity {
		return only + "Lleva cuántos resultados hay, de qué herramienta y en qué cambio."
	}
	if name == AnalysisRegression {
		return only + "Lleva qué empeoró (errores o cobertura), cuánto y en qué cambio."
	}
	if name == TokenUsageReported || name == TokenUsageDeleted {
		return only + "Dice quién envió o borró gasto de tokens, que es de los miembros: mándalo solo adonde lo lean ellos."
	}
	if name == QueueAdded {
		return only + "Lleva el número del issue, su prioridad, lo que pide saber y el enlace; no su título ni su texto."
	}
	if name == QueueExhausted {
		return only + "Lleva el número del issue, quién lo tuvo al final y cuántos intentos; no lo que se escribió."
	}
	switch name {
	case QueueTaken:
		return only + "Lleva el número del issue, qué agente lo tomó y hasta cuándo es suyo; no su título ni su texto."
	case QueueReleased, QueueRelayed, QueueFailed:
		return only + "Lleva el número del issue, qué agente lo tenía y los intentos; no lo que dejó escrito."
	case QueueRemoved:
		return only + "Lleva el número del issue y, si alguien lo tenía, qué agente."
	case QueueDrained:
		return only + "Sale una vez cuando no queda nada que repartir ni tomado. Lleva cuántas terminaron, cuántas quedaron agotadas y el enlace."
	case QueueUnmatched:
		return only + "Lleva el número del issue y si es porque nadie ha pedido tarea o porque ninguno sirve."
	case QueueCapped:
		return only + "Lleva el número del issue, qué agente la tiene, lo que lleva contra su tope (tokens declarados por él) y si se le quitó."
	}
	if name == SwarmStalled || name == SwarmRecovered {
		return only + "Dice qué se atascó, con rutas de archivos, números de issue y el enlace, que es de los miembros."
	}
	if name == AgentStopped || name == AgentResumed {
		return only + "Lleva qué agente y por qué (un tope, su horario, un presupuesto, una parada o una pausa); no las cifras ni el motivo escrito."
	}
	if name == TaskFinished || name == TaskHeld {
		return only + "Lleva el nombre de la tarea, sobre qué cambio y cómo salió; no su registro."
	}
	if name == AgentContained {
		return only + "Lleva qué agente y el enlace; no lo que se le quitó ni el motivo."
	}
	if name == AgentErrandRead {
		return only + "Lleva qué agente, quién mandó el recado y el enlace; no lo que decía."
	}
	if name == AgentStuck {
		return only + "Lleva qué agente y el enlace; no lo que dijo."
	}
	if name == WebhookPaused {
		return only + "Para que otro canal se entere de que un webhook dejó de entregar. Lleva su identificador, el motivo y el enlace; no su nombre ni su dirección."
	}
	if name == PushMirrorPaused {
		return only + "Lleva el motivo y el enlace a los ajustes; no el repositorio de destino ni su credencial."
	}
	return only + "Lleva qué agente, el issue si lo hay y el enlace, que pide ser miembro; no lo que se preguntó ni lo que se respondió."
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

// TypeLabel es el nombre que ve la persona.
func TypeLabel(name string) string {
	switch name {
	case Ping:
		return "Prueba"
	case DailyReport:
		return "Parte diario"
	}
	for _, t := range Types {
		if t.Name == name {
			return t.Label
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
	where := ""
	if e.Project != nil {
		where = e.Org + "/" + e.Project.Slug // dos organizaciones pueden tener proyectos con el mismo nombre visible
	}
	d := e.Data
	s := Summary{URL: str(d, "url"), Severity: "info"}
	switch e.Type {
	case DailyReport:
		summarizeDaily(&s, where, d)
	case Ping:
		s.Title = "Prueba de webhook de jighub"
		s.Detail = "Si ves esto, la dirección recibe los eventos."
		s.Severity = "ok"
	case LandCreated:
		s.Title = fmt.Sprintf("@%s entró en %s", str(d, "tx"), where)
		s.Detail = cut(str(d, "motive"), 300)
		if a := str(d, "agent"); a != "" {
			s.Detail = a + ": " + s.Detail
		}
	case HistoryUploaded:
		s.Title = fmt.Sprintf("Se subió historia de git a %s: de @%s a @%s", where, str(d, "from"), str(d, "to"))
	case VerifyGreen:
		s.Title = fmt.Sprintf("%s está en verde en @%s", where, str(d, "tip"))
		s.Severity = "ok"
	case VerifyRed:
		s.Title = fmt.Sprintf("%s quedó en rojo en @%s", where, str(d, "tip"))
		s.Severity = "warn"
	case IncidentOpened:
		s.Title = "Incidente abierto en " + where
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Detail = cut(str(d, "summary"), 400)
		s.Severity = "warn"
	case IncidentClosed:
		s.Title = "Incidente cerrado en " + where
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Severity = "ok"
	case IncidentNoteAdded:
		s.Title = where + ": se anotó algo en el incidente " + str(d, "id")
		s.Detail = whoDid(e)
	case IncidentNoteDeleted:
		s.Title = where + ": se borró una nota del incidente " + str(d, "id")
		s.Detail = whoDid(e)
	case Revert:
		s.Title = fmt.Sprintf("El servidor revirtió @%s en %s", str(d, "tx"), where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Detail = cut(str(d, "motive")+"\n"+str(d, "summary"), 400)
		s.Severity = "warn"
	case ReviewConcern:
		s.Title = fmt.Sprintf("%s dejó reparos en @%s", str(d, "by"), str(d, "tx"))
		s.Detail = cut(str(d, "text"), 400)
		s.Severity = "warn"
	case ApprovalPending:
		s.Title = fmt.Sprintf("%s espera aprobación en %s", str(d, "id"), where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Detail = cut(str(d, "motive"), 300)
		s.Severity = "warn"
	case ApprovalDecided:
		verb := map[string]string{"landed": "se aprobó y entró", "approved": "se aprobó", "rejected": "se rechazó", "withdrawn": "se retiró", "blocked": "se aprobó, pero no pudo entrar"}[str(d, "state")]
		if verb == "" {
			verb = "tiene resultado"
		}
		s.Title = where + ": " + str(d, "id") + " " + verb
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Detail = cut(str(d, "motive"), 300)
		switch str(d, "state") {
		case "landed", "approved":
			s.Severity = "ok"
		case "rejected", "blocked":
			s.Severity = "warn"
		}
	case FreezeCreated:
		s.Title = where + ": congelación del " + str(d, "starts_at") + " al " + str(d, "ends_at")
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case FreezeEnded:
		s.Title = where + ": se quitó una congelación"
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Severity = "ok"
	case FreezePassRequested:
		s.Title = where + ": " + str(d, "who") + " pide un pase para saltarse una congelación"
		s.Severity = "warn"
	case FreezePassDecided:
		who := str(d, "who")
		switch str(d, "state") {
		case congelacion.PassOpened:
			s.Title, s.Severity = where+": "+who+" abrió su pase y puede saltarse una congelación", "warn"
		case congelacion.PassApproved:
			s.Title, s.Severity = where+": "+who+" tiene pase para saltarse una congelación", "warn"
		case congelacion.PassRejected:
			s.Title = where + ": no le dieron el pase a " + who
		default:
			s.Title = where + ": " + who + " retiró su petición de pase"
		}
	case IssueOpened:
		s.Title = fmt.Sprintf("Issue #%s abierto: %s", str(d, "number"), str(d, "title"))
	case IssueClosed:
		s.Title = fmt.Sprintf("Issue #%s cerrado: %s", str(d, "number"), str(d, "title"))
		s.Severity = "ok"
	case IssueReopened:
		s.Title = fmt.Sprintf("Issue #%s reabierto: %s", str(d, "number"), str(d, "title"))
	case PlanCreated:
		s.Title = fmt.Sprintf("%s: se creó el plan #%s", where, str(d, "number"))
		if tasks, ok := d["tasks"].([]any); ok {
			s.Title += fmt.Sprintf(" (%d tareas)", len(tasks))
		}
	case PlanCompleted:
		s.Title = fmt.Sprintf("%s: se cerraron las %s tareas del plan #%s", where, str(d, "total"), str(d, "number"))
		s.Severity = "ok"
	case IssueTransferred:
		s.Title = fmt.Sprintf("Issue #%s trasladado fuera de %s", str(d, "number"), where)
		if to := str(d, "moved_to"); to != "" {
			s.Title = fmt.Sprintf("Issue #%s de %s trasladado a %s#%s", str(d, "number"), where, to, str(d, "moved_number"))
		}
	case MilestoneClosed:
		s.Title = fmt.Sprintf("%s: se cerró el hito «%s»", where, str(d, "title"))
		s.Severity = "ok"
	case MilestoneReopened:
		s.Title = fmt.Sprintf("%s: se reabrió el hito «%s»", where, str(d, "title"))
	case DiscussionCreated:
		s.Title = fmt.Sprintf("Discusión #%s abierta: %s", str(d, "number"), str(d, "title"))
	case DiscussionAnswered:
		s.Title = fmt.Sprintf("Discusión #%s respondida: %s", str(d, "number"), str(d, "title"))
		s.Severity = "ok"
	case DiscussionUnanswered:
		s.Title = fmt.Sprintf("Discusión #%s sin respuesta aceptada otra vez: %s", str(d, "number"), str(d, "title"))
	case DiscussionClosed:
		s.Title = fmt.Sprintf("Discusión #%s cerrada: %s", str(d, "number"), str(d, "title"))
	case DiscussionReopened:
		s.Title = fmt.Sprintf("Discusión #%s reabierta: %s", str(d, "number"), str(d, "title"))
	case ConversationLocked:
		s.Title = where + ": se bloqueó la conversación de " + subjectRef(d)
		s.Severity = "warn"
	case ConversationUnlocked:
		s.Title = where + ": se desbloqueó la conversación de " + subjectRef(d)
	case InteractionLimited:
		s.Title = where + ": se limitó quién puede participar"
		if until := str(d, "until"); until != "" {
			s.Detail = "Hasta " + until + "."
		}
		s.Severity = "warn"
	case InteractionLifted:
		s.Title = where + ": se quitó el límite de participación"
	case ContributorNew:
		who := e.Actor
		if who == "" {
			who = "Alguien"
		}
		s.Title = where + ": " + who + " contribuye por primera vez"
		s.Detail = "Empezó por " + subjectRef(d) + "."
	case ReviewRequested:
		s.Title = where + ": pidieron a " + str(d, "who") + " que revise " + subjectRef(d)
	case ReviewRequestRemoved:
		s.Title = where + ": ya no se le pide a " + str(d, "who") + " que revise " + subjectRef(d)
	case ReviewSubmitted:
		verb := map[string]string{"ok": "dio el visto bueno a", "approve": "aprobó", "request_changes": "pidió cambios en", "comment": "comentó la revisión de"}[str(d, "verdict")]
		if verb == "" {
			verb = "revisó"
		}
		who := e.Actor
		if who == "" {
			who = "Alguien"
		}
		s.Title = where + ": " + who + " " + verb + " " + subjectRef(d)
		if str(d, "verdict") == "request_changes" {
			s.Severity = "warn"
		}
	case ReviewDismissed:
		s.Title = where + ": se retiró un veredicto en " + subjectRef(d)
	case ConcernResolved:
		s.Title = where + ": se resolvió un reparo en " + subjectRef(d)
		s.Severity = "ok"
	case AssigneeAdded:
		s.Title = where + ": asignaron a " + str(d, "who") + " " + subjectRef(d)
	case AssigneeRemoved:
		s.Title = where + ": quitaron a " + str(d, "who") + " de " + subjectRef(d)
	case LabelAdded:
		s.Title = where + ": se puso «" + str(d, "label") + "» en " + subjectRef(d)
	case LabelRemoved:
		s.Title = where + ": se quitó «" + str(d, "label") + "» de " + subjectRef(d)
	case CommentCreated:
		who := e.Actor
		if who == "" {
			who = "Alguien"
		}
		s.Title = who + " comentó"
		if sub, ok := d["subject"].(map[string]any); ok {
			if t := str(sub, "title"); t != "" {
				s.Title += " en " + t
			}
		}
		s.Detail = cut(str(d, "body"), 400)
	case CommentEdited:
		s.Title = where + ": se editó un comentario en " + subjectRef(d)
	case CommentDeleted:
		s.Title = where + ": se borró un comentario en " + subjectRef(d)
	case ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened:
		verb := map[string]string{ProposalOpened: "abierta", ProposalUpdated: "actualizada", ProposalMerged: "unida", ProposalClosed: "cerrada", ProposalReopened: "reabierta"}[e.Type]
		s.Title = fmt.Sprintf("Propuesta #%s %s: %s", str(d, "number"), verb, str(d, "title"))
		if e.Type == ProposalMerged {
			s.Severity = "ok"
		}
	case ProposalAutoMergeCanceled:
		s.Title = fmt.Sprintf("Propuesta #%s: se canceló «unir cuando pase»: %s", str(d, "number"), str(d, "title"))
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case ReleasePublished:
		s.Title = fmt.Sprintf("Versión %s publicada en %s", str(d, "name"), where)
		if n := str(d, "discussion"); n != "" {
			s.Detail = "Se conversa en la discusión #" + n + "."
		}
		s.Severity = "ok"
	case ReleaseEdited:
		s.Title = fmt.Sprintf("Se editó la versión %s de %s", str(d, "name"), where)
	case ReleaseWithdrawn:
		s.Title = fmt.Sprintf("Se retiró la versión %s de %s", str(d, "name"), where)
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case ReleaseRestored:
		s.Title = fmt.Sprintf("La versión %s de %s vuelve a ofrecerse", str(d, "name"), where)
		s.Severity = "ok"
	case TrunkLand:
		s.Title = fmt.Sprintf("%s@%s entró en %s", str(d, "trunk"), str(d, "tx"), where)
		s.Detail = cut(str(d, "motive"), 300)
		if a := str(d, "agent"); a != "" {
			s.Detail = a + ": " + s.Detail
		}
	case TrunkGreen:
		s.Title = fmt.Sprintf("%s está en verde en %s@%s", where, str(d, "trunk"), str(d, "tip"))
		s.Severity = "ok"
	case TrunkRed:
		s.Title = fmt.Sprintf("%s quedó en rojo en %s@%s", where, str(d, "trunk"), str(d, "tip"))
		s.Severity = "warn"
	case TrunkCreated:
		s.Title = fmt.Sprintf("Tronco %s creado en %s", str(d, "name"), where)
	case TrunkClosed:
		s.Title = fmt.Sprintf("Tronco %s cerrado en %s", str(d, "name"), where)
		s.Detail = cut(str(d, "reason"), 300)
	case MarkerCreated, MarkerMoved, MarkerDeleted:
		verb := map[string]string{MarkerCreated: "creado", MarkerMoved: "movido", MarkerDeleted: "borrado"}[e.Type]
		s.Title = fmt.Sprintf("Marcador @%s %s en %s", str(d, "name"), verb, where)
		if e.Type != MarkerDeleted {
			s.Title += ": apunta a @" + str(d, "tx")
			if t := str(d, "trunk"); t != "" {
				s.Title += " de " + t
			}
		}
		s.Detail = cut(str(d, "reason"), 300)
	case PackagePublished:
		s.Title = fmt.Sprintf("Paquete %s@%s publicado desde %s", str(d, "name"), str(d, "version"), where)
		s.Severity = "ok"
	case PackageRetracted:
		s.Title = fmt.Sprintf("Se retiró %s@%s", str(d, "name"), str(d, "version"))
		s.Severity = "warn"
	case CheckReported:
		state := str(d, "state")
		s.Title = fmt.Sprintf("%s: %s en @%s", str(d, "name"), map[string]string{"pending": "pendiente", "success": "pasó", "failure": "falló", "error": "con error"}[state], str(d, "tx"))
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
		s.Title = where + ": la tarea «" + str(d, "task") + "» espera aprobación"
		s.Severity = "warn"
	case Deployment:
		summarizeDeployment(&s, d, where)
	case EnvironmentLocked:
		s.Title = where + ": se bloqueó el entorno " + str(d, "environment")
		s.Detail = cut(str(d, "reason"), 300)
		s.Severity = "warn"
	case EnvironmentUnlocked:
		s.Title = where + ": se desbloqueó el entorno " + str(d, "environment")
		s.Severity = "ok"
	case AnalysisSecurity:
		s.Title = "Resultados de seguridad graves nuevos en " + where
		s.Detail = fmt.Sprintf("En @%s: %s en total, %s críticos y %s altos, según «%s».",
			str(d, "tx"), str(d, "count"), str(d, "critical"), str(d, "high"), str(d, "tool"))
		s.Severity = "warn"
	case AnalysisRegression:
		if str(d, "what") == "coverage" {
			s.Title = "Baja la cobertura en " + where
			s.Detail = fmt.Sprintf("En @%s: del %s al %s («%s»).", str(d, "tx"), str(d, "before"), str(d, "after"), str(d, "tool"))
		} else {
			s.Title = "Errores nuevos en " + where
			s.Detail = fmt.Sprintf("En @%s: %s, sobre todo según «%s».", str(d, "tx"), str(d, "count"), str(d, "tool"))
		}
		s.Severity = "warn"
	case QuestionAsked:
		s.Title = where + ": " + str(d, "agent") + " hizo una pregunta"
		if d["blocked"] == true {
			s.Title += " y está parado"
			s.Severity = "warn"
		}
	case QuestionAnswered:
		s.Title = where + ": respondieron a " + str(d, "agent")
		if by := str(d, "answered_by"); by != "" {
			s.Title = where + ": " + by + " respondió a " + str(d, "agent")
		}
		s.Severity = "ok"
	case QueueAdded:
		s.Title = fmt.Sprintf("%s: #%s quedó en la cola de agentes (prioridad %s)", where, str(d, "number"), str(d, "priority"))
	case QueueExhausted:
		s.Title = fmt.Sprintf("%s: #%s agotó sus intentos en la cola (%s de %s) y espera a una persona", where, str(d, "number"), str(d, "tries"), str(d, "max_tries"))
		s.Severity = "warn"
	case QueueTaken:
		s.Title = fmt.Sprintf("%s: %s tomó #%s de la cola", where, str(d, "agent"), str(d, "number"))
	case QueueReleased:
		s.Title = fmt.Sprintf("%s: %s soltó #%s y vuelve a la cola", where, str(d, "agent"), str(d, "number"))
		if str(d, "outcome") == OutcomeTakenBack {
			s.Title = fmt.Sprintf("%s: le quitaron #%s a %s", where, str(d, "number"), str(d, "agent"))
		}
	case QueueRelayed:
		s.Title = fmt.Sprintf("%s: %s dejó #%s de relevo", where, str(d, "agent"), str(d, "number"))
	case QueueFailed:
		s.Title = fmt.Sprintf("%s: caducó #%s, que tenía %s", where, str(d, "number"), str(d, "agent"))
		if str(d, "outcome") == OutcomeReverted {
			s.Title = fmt.Sprintf("%s: #%s vuelve a la cola: se revirtió @%s, de %s", where, str(d, "number"), str(d, "tx"), str(d, "agent"))
		}
		s.Severity = "warn"
	case QueueRemoved:
		s.Title = fmt.Sprintf("%s: #%s salió de la cola de agentes", where, str(d, "number"))
	case QueueUnmatched:
		s.Title = fmt.Sprintf("%s: ningún agente puede tomar #%s", where, str(d, "number"))
		s.Detail = "Ninguno de los que han pedido tarea en 24 horas sirve para ella."
		if str(d, "reason") == issues.ReasonNobodyAsked {
			s.Detail = "Ningún agente ha pedido tarea en 24 horas."
		}
		s.Severity = "warn"
	case QueueDrained:
		s.Title = where + ": la cola de agentes quedó sin tareas"
		s.Detail = fmt.Sprintf("Terminadas: %s. Agotadas: %s.", str(d, "done"), str(d, "exhausted"))
		s.Severity = "ok"
		if str(d, "exhausted") != "0" {
			s.Severity = "warn"
		}
	case QueueCapped:
		s.Title = fmt.Sprintf("%s: #%s llegó a su tope", where, str(d, "number"))
		s.Detail = "La tarea pasó sus minutos o los tokens que el agente dice haber gastado."
		if d["released"] == true {
			s.Detail = "Se le quitó a quien la tenía y cuenta un intento."
		}
		s.Severity = "warn"
	case SwarmStalled:
		s.Title = where + ": " + str(d, "title")
		s.Detail = cut(str(d, "detail"), 400)
		s.Severity = "warn"
	case WebhookPaused:
		s.Title = where + ": un webhook se pausó y ya no entrega"
		switch str(d, "reason") {
		case PausedGone:
			s.Detail = "El destino respondió que ya no existe (410)."
		case PausedAddress:
			s.Detail = "Su dirección ya no vale en esta instalación."
		default:
			s.Detail = str(d, "failures") + " entregas seguidas fallaron."
		}
		s.Detail += " Se vuelve a encender en sus ajustes."
		s.Severity = "warn"
	case PushMirrorPaused:
		s.Title = where + ": se dejó de enviar al git externo"
		s.Detail = "El motivo está en los ajustes del envío."
		s.Severity = "warn"
	case SwarmRecovered:
		s.Title = where + ": se destrabó (" + str(d, "title") + ")"
		s.Severity = "ok"
	case AgentStopped:
		who := str(d, "agent")
		if who == "" {
			who = "los agentes"
			s.Title = where + ": " + who + " quedaron parados"
		} else {
			s.Title = where + ": " + who + " quedó parado"
		}
		switch str(d, "reason") {
		case StopPerHour:
			s.Title += " por su tope de cambios por hora"
		case StopMaxFiles:
			s.Title += " por su tope de archivos por cambio"
			s.Detail = "El cambio es @" + str(d, "tx") + "."
		case StopBudget:
			s.Title += " por el presupuesto de tokens"
		case StopOffHours:
			s.Title += " por estar fuera de su horario"
		case StopReverts:
			s.Title = where + ": la cola dejó de dar tareas a un agente por reversiones"
			if a := str(d, "agent"); a != "" {
				s.Title = where + ": la cola dejó de dar tareas a " + a + " por reversiones"
			}
		case StopHalted:
			s.Title += ": lo paró una persona"
			if str(d, "agent") == "" {
				s.Title = where + ": una persona paró el enjambre"
			}
		case StopPaused:
			s.Title = where + ": " + who + " quedó en pausa"
		}
		s.Severity = "warn"
	case AgentResumed:
		who := str(d, "agent")
		if who == "" {
			who = "el enjambre"
		}
		s.Title = where + ": " + who + " vuelve a poder actuar"
		s.Severity = "ok"
	case AgentContained:
		s.Title = where + ": se contuvo a " + str(d, "agent")
		s.Severity = "warn"
	case AgentStuck:
		s.Title = where + ": " + str(d, "agent") + " dice que está atascado"
		s.Severity = "warn"
	case AgentErrandRead:
		s.Title = where + ": " + str(d, "agent") + " leyó el recado de " + str(d, "by")
		s.Severity = "ok"
	case ProjectVisibility, ProjectArchived, ProjectReopened, ProjectRenamed, ProjectForked, SiteEnabled, SiteDisabled,
		BoardPublished, BoardUnpublished:
		s.Title = where + ": " + hechos.Title(e.Type, d)
		s.Detail = whoDid(e)
	case ProjectDerived:
		s.Title = fmt.Sprintf("%s: lo derivaron en %s", where, str(d, "derived_project"))
		s.Detail = whoDid(e)
	case WikiCreated, WikiEdited, WikiDeleted, WikiRestored:
		verb := map[string]string{WikiCreated: "creó", WikiEdited: "editó", WikiDeleted: "borró", WikiRestored: "recuperó"}[e.Type]
		s.Title = where + ": se " + verb + " una página de la wiki"
		if t := str(d, "title"); t != "" {
			s.Title += " («" + t + "»)"
		}
		s.Detail = whoDid(e)
	case ProjectCited:
		mark := "#"
		if str(d, "source_kind") == "land" {
			mark = "@"
		}
		s.Title = fmt.Sprintf("%s: lo citan desde %s%s%s", where, str(d, "source_project"), mark, str(d, "source_key"))
		s.Detail = whoDid(e)
	case TokenUsageReported:
		s.Title = fmt.Sprintf("%s: se anotaron %s tokens", where, str(d, "total_tokens"))
		s.Detail = whoDid(e)
	case TokenUsageDeleted:
		s.Title = where + ": se borró gasto de tokens"
		s.Detail = whoDid(e)
	default:
		s.Title = e.Type + " en " + where
	}
	return s
}

// subjectRef nombra el sujeto de una conversación sin su título.
func subjectRef(d map[string]any) string {
	sub, _ := d["subject"].(map[string]any)
	if sub == nil {
		return "algo"
	}
	switch kind, key := str(sub, "kind"), str(sub, "key"); kind {
	case "issue":
		return "issue #" + key
	case "proposal":
		return "la propuesta #" + key
	case "discussion":
		return "la discusión #" + key
	case "land":
		return "@" + key
	default:
		return kind + " " + key
	}
}

// whoDid dice quién lo hizo y, si fue un agente, quién responde por él.
func whoDid(e Envelope) string {
	if e.Actor == "" {
		return ""
	}
	out := "Lo hizo " + e.Actor
	if r := str(e.Data, "responsible"); r != "" {
		out += " (responde " + r + ")"
	}
	return out
}
