package api

// El «no» a un dato dice además, en `error.details`, qué campo es y qué admite (campoerr). Los errores fijos del dominio lo
// tienen en fieldRules; los que escriben su texto al vuelo lo traen colgado (campoerr.Con), que manda sobre la tabla.

import (
	"errors"
	"net/http"

	"jighub/internal/analysis"
	"jighub/internal/automations"
	"jighub/internal/campoerr"
	"jighub/internal/checks"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/replies"
	"jighub/internal/review"
	"jighub/internal/roadmap"
	"jighub/internal/webhooks"
)

const (
	expectedDay   = "una fecha AAAA-MM-DD"
	expectedColor = "seis cifras hexadecimales, por ejemplo 2563eb"
)

var stateOpenClosed = campoerr.Dato{Field: "state", Allowed: []string{"open", "closed"}}

var badCommentID = campoerr.Dato{Field: "comment_id", Expected: "un identificador (UUID)"}

var discussionBody = campoerr.Dato{Field: "body", Expected: "texto que no esté vacío; el máximo va en bytes", Max: conv.MaxBody}

var versionRequired = campoerr.Dato{Field: "version", Expected: "el número de la versión de la propuesta", Min: 1}

var fieldRules = []struct {
	err  error
	dato campoerr.Dato
}{
	// issues, hitos y tipos
	{issues.ErrTitle, campoerr.Dato{Field: "title", Min: 1, Max: 200}},
	{issues.ErrReason, campoerr.Dato{Field: "state_reason", Allowed: []string{issues.Resolved, issues.NotPlanned, issues.Duplicate}}},
	{issues.ErrDuplicate, campoerr.Dato{Field: "duplicate_of", Expected: "el número del issue del que es copia"}},
	{issues.ErrAuthorReason, campoerr.Dato{Field: "comment", Expected: "texto que diga qué sigue fallando"}},
	{issues.ErrAssignee, campoerr.Dato{Field: "assignees", Expected: "handles sin @ de GET …/assignees"}},
	{issues.ErrKind, campoerr.Dato{Field: "kind", Allowed: issues.Kinds}},
	{issues.ErrStatus, campoerr.Dato{Field: "status", Allowed: issues.Statuses}},
	{issues.ErrLockReason, campoerr.Dato{Field: "lock_reason", Allowed: issues.LockReasons[1:]}},
	{issues.ErrType, campoerr.Dato{Field: "type", Expected: "un tipo de issue de la organización"}},
	{issues.ErrEstimate, campoerr.Dato{Field: "estimate", Expected: "un entero de 0 a 999; en tallas, XS, S, M, L, XL o XXL"}},
	{issues.ErrEstimatesOff, campoerr.Dato{Field: "estimate", Expected: "nada: el proyecto no usa estimaciones"}},
	{issues.ErrEstimateScale, campoerr.Dato{Field: "scale", Expected: "vacía para apagarla", Allowed: []string{issues.EstimatePoints, issues.EstimateSizes}}},
	{issues.ErrDue, campoerr.Dato{Field: "due_on", Expected: expectedDay}},
	{issues.ErrMilestone, campoerr.Dato{Field: "milestone", Expected: "el título de un hito del proyecto"}},
	{issues.ErrMilestoneDue, campoerr.Dato{Field: "due_on", Expected: expectedDay}},
	{issues.ErrMilestoneTit, campoerr.Dato{Field: "title", Expected: "sin comillas ni comas", Min: 1, Max: 80}},
	{issues.ErrMilestoneMoveTo, campoerr.Dato{Field: "move_open_to", Expected: "el id o el título de otro hito abierto, o none"}},
	{issues.ErrCrossRel, campoerr.Dato{Field: "relation", Allowed: []string{"blocked_by", "blocks", "parent", "sub_issue"}}},
	{issues.ErrTransferSame, campoerr.Dato{Field: "project", Expected: "otro proyecto de la organización"}},
	{issues.ErrTransferProject, campoerr.Dato{Field: "project", Expected: "un proyecto sin archivar de la organización"}},
	{issues.ErrOrder, campoerr.Dato{Field: "sub_issues_order", Expected: "sub-issues de este issue, cada uno una vez"}},
	{issues.ErrTypeName, campoerr.Dato{Field: "name", Expected: "sin comillas, comas, dos puntos ni saltos de línea", Min: 1, Max: 30}},
	{issues.ErrTypeReserved, campoerr.Dato{Field: "name", Expected: "un nombre que no sea issue, pregunta, idea, ninguno ni none"}},
	{issues.ErrTypeColor, campoerr.Dato{Field: "color", Expected: expectedColor}},
	{issues.ErrQueueMove, campoerr.Dato{Field: "to", Allowed: issues.QueueMoves}},
	{issues.ErrViewKind, campoerr.Dato{Field: "kind", Allowed: issues.ViewKinds}},
	{review.ErrState, campoerr.Dato{Field: "state", Allowed: review.States}},
	{roadmap.ErrMilestoneAction, campoerr.Dato{Field: "action", Allowed: roadmap.MilestoneActions}},
	// conversación
	{conv.ErrEmpty, campoerr.Dato{Field: "body", Expected: "texto que no esté vacío"}},
	{conv.ErrTooLong, campoerr.Dato{Field: "body", Expected: "texto; el máximo va en bytes", Max: conv.MaxBody}},
	{conv.ErrBadEmoji, campoerr.Dato{Field: "emoji", Allowed: emojiKeys()}},
	{conv.ErrBadSubscription, campoerr.Dato{Field: "state", Allowed: []string{"subscribed", "muted"}}},
	// etiquetas
	{labels.ErrNotFound, campoerr.Dato{Field: "labels", Expected: "etiquetas del proyecto"}},
	{labels.ErrName, campoerr.Dato{Field: "name", Expected: "sin comillas, comas ni saltos de línea", Min: 1, Max: 50}},
	{labels.ErrColor, campoerr.Dato{Field: "color", Expected: expectedColor}},
	{labels.ErrDesc, campoerr.Dato{Field: "description", Max: 200}},
	// automatizaciones e issues que se repiten
	{automations.ErrDays, campoerr.Dato{Field: "days", Min: 1, Max: automations.MaxStaleDays}},
	{automations.ErrPair, campoerr.Dato{Field: "action", Expected: "con opened, labeled o fixed: assign o label; con labeled, además queue; con opened o labeled, además due; con closed, assign o label; con stale, notify o unassign"}},
	{automations.ErrTemplate, campoerr.Dato{Field: "template", Expected: "el nombre de archivo de una plantilla de issue, sin extensión"}},
	{automations.ErrTemplateRequired, campoerr.Dato{Field: "template", Expected: "una plantilla de issue del proyecto, y sin plan"}},
	{automations.ErrTemplateBody, campoerr.Dato{Field: "body", Expected: "vacío cuando va template"}},
	{automations.ErrPlanExtras, campoerr.Dato{Field: "plan", Expected: "sin template, assignees, type, queue, priority, needs, folders, size ni level"}},
	{automations.ErrQueueFields, campoerr.Dato{Field: "queue", Expected: "true cuando va priority, needs, folders, size o level"}},
	{automations.ErrMaxOpen, campoerr.Dato{Field: "max_open", Expected: "con skip_if_open en false", Min: 2, Max: automations.MaxMaxOpen}},
	{automations.ErrPlanSize, campoerr.Dato{Field: "plan", Expected: "un plan que no pase del máximo que admite"}},
	{issues.ErrPriority, campoerr.Dato{Field: "priority", Allowed: []string{"alta", "normal", "baja"}}},
	{issues.ErrQueueSkill, campoerr.Dato{Field: "needs", Expected: "palabras de hasta 30 letras o números (admite + # . _ -), hasta 10"}},
	{issues.ErrQueueSize, campoerr.Dato{Field: "size", Allowed: []string{"pequeña", "mediana", "grande"}}},
	{issues.ErrQueueLevel, campoerr.Dato{Field: "level", Allowed: []string{"bajo", "medio", "alto"}}},
	{issues.ErrQueueFolder, campoerr.Dato{Field: "folders", Expected: "rutas dentro del proyecto, sin «..»"}},
	{issues.ErrQueueFolders, campoerr.Dato{Field: "folders", Expected: "hasta 10 carpetas"}},
	// respuestas guardadas y plantillas de respuesta
	{replies.ErrTitle, campoerr.Dato{Field: "title", Min: 1, Max: replies.MaxTitle}},
	{replies.ErrBody, campoerr.Dato{Field: "body", Min: 1, Max: replies.MaxBody}},
	// checks e informes de análisis
	{checks.ErrName, campoerr.Dato{Field: "name", Expected: "sin saltos de línea", Min: 1, Max: checks.MaxName}},
	{checks.ErrState, campoerr.Dato{Field: "state", Allowed: []string{checks.Pending, checks.Success, checks.Failure, checks.Error}}},
	{checks.ErrSummary, campoerr.Dato{Field: "summary", Max: checks.MaxSummary}},
	{checks.ErrURL, campoerr.Dato{Field: "url", Expected: "https:// con un nombre de sitio, sin usuario ni contraseña", Max: checks.MaxURL}},
	{checks.ErrReserved, campoerr.Dato{Field: "name", Expected: "un nombre que no empiece por «jighub/» ni haya escrito otra fuente"}},
	{analysis.ErrReason, campoerr.Dato{Field: "reason", Expected: "texto que no esté vacío", Max: 500}},
	{analysis.ErrCause, campoerr.Dato{Field: "cause", Allowed: []string{"false_positive", "wont_fix", "used_in_tests", "accepted_risk", "other"}}},
	{analysis.ErrBatch, campoerr.Dato{Field: "ids", Min: 1, Max: 100}},
	// preguntas de los agentes
	{issues.ErrQuestionText, campoerr.Dato{Field: "question", Expected: "texto que no esté vacío", Max: issues.QuestionMaxText}},
	{issues.ErrQuestionOptions, campoerr.Dato{Field: "options", Expected: "de 2 a 4, distintas y de hasta 120 caracteres, o ninguna", Min: 2, Max: 4}},
	{issues.ErrQuestionPath, campoerr.Dato{Field: "path", Max: 300}},
	{issues.ErrQuestionElse, campoerr.Dato{Field: "if_no_answer", Max: issues.QuestionMaxFallback}},
	{issues.ErrQuestionWait, campoerr.Dato{Field: "wait_minutes", Expected: "con if_no_answer", Min: 5}},
	// webhooks
	{webhooks.ErrName, campoerr.Dato{Field: "name", Min: 1, Max: 80}},
	{webhooks.ErrURL, campoerr.Dato{Field: "url", Expected: "https:// con un nombre público, sin usuario ni contraseña, entera"}},
	{webhooks.ErrFormat, campoerr.Dato{Field: "format", Allowed: []string{"json", "slack", "discord", "teams", webhooks.FormatTelegram}}},
	{webhooks.ErrEvents, campoerr.Dato{Field: "events", Expected: "al menos un evento, o «*»", Min: 1}},
	{webhooks.ErrLabels, campoerr.Dato{Field: "labels", Expected: "de 1 a 50 caracteres, sin comillas, comas ni saltos de línea", Max: webhooks.MaxLabels}},
	{webhooks.ErrPaths, campoerr.Dato{Field: "paths", Expected: "un archivo, una carpeta/ o un patrón con *, ? o **, sin barra inicial", Max: webhooks.MaxPathFilters}},
	{webhooks.ErrTrunks, campoerr.Dato{Field: "trunks", Expected: "un nombre de tronco (principal, v1) o un patrón con * o ?", Max: webhooks.MaxTrunkFilters}},
	{webhooks.ErrTelegramToken, campoerr.Dato{Field: "token", Expected: "el token del bot entero, como lo da @BotFather"}},
	{webhooks.ErrTelegramChat, campoerr.Dato{Field: "chat_id", Expected: "un número o el @nombre de un canal"}},
	{webhooks.ErrTelegramURL, campoerr.Dato{Field: "url", Expected: "vacía con el formato telegram"}},
	{webhooks.ErrURLIsTelegram, campoerr.Dato{Field: "format", Expected: "telegram, con token y chat_id y sin url"}},
	{webhooks.ErrDailyScope, campoerr.Dato{Field: "daily_report", Expected: "un webhook de proyecto con formato de chat"}},
	{webhooks.ErrDailyHour, campoerr.Dato{Field: "daily_report", Expected: "hour de 0 a 23"}},
	{webhooks.ErrDailyZone, campoerr.Dato{Field: "daily_report", Expected: "timezone como America/Bogota o UTC"}},
	{webhooks.ErrTemplateFormat, campoerr.Dato{Field: "body_template", Expected: "vacía salvo con el formato json"}},
	{webhooks.ErrTemplateBodySize, campoerr.Dato{Field: "body_template", Expected: "un cuerpo que no pase del máximo en bytes", Max: webhooks.MaxTemplateBody}},
}

func emojiKeys() []string {
	keys := make([]string, 0, len(conv.Emojis))
	for _, e := range conv.Emojis {
		keys = append(keys, e.Key)
	}
	return keys
}

// webhookEvents son los eventos que un webhook puede pedir.
func webhookEvents() []string {
	names := []string{webhooks.Wildcard}
	for _, t := range webhooks.Types {
		names = append(names, t.Name)
	}
	return names
}

// fieldOf dice qué campo no vale según err.
func fieldOf(err error) (campoerr.Dato, bool) {
	if d, ok := campoerr.De(err); ok {
		return d, true
	}
	for _, r := range fieldRules {
		if errors.Is(err, r.err) {
			return r.dato, true
		}
	}
	return campoerr.Dato{}, false
}

// failField es fail para el «no» a un dato: con su campo en `error.details` si se sabe cuál es.
func failField(w http.ResponseWriter, status int, code, msg string, err error) {
	if d, ok := fieldOf(err); ok {
		failDetails(w, status, code, msg, d)
		return
	}
	fail(w, status, code, msg)
}
