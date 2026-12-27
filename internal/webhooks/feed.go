package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/hechos"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Los eventos que se recogen con GET …/projects/{o}/{p}/events (para quien no puede recibir un webhook: un bot en la máquina de
// una persona) salen de la tabla `events`. Los del Hub ya están allí; los de la conversación, las versiones, la CI y el
// verificador los anota el Bridge aquí, haya o no webhooks. De estos no se guarda nada que alguien haya escrito (ni títulos ni
// cuerpos): solo números e identificadores. Quien quiere el texto lo pide por su ruta, con sus permisos de ese momento, y
// eliminar un texto no tiene que buscar otra copia.

// feedTypes son los tipos que el Bridge anota; su clase en `events` es el propio nombre del tipo.
var feedTypes = []string{VerifyGreen, VerifyRed, IssueOpened, IssueClosed, IssueReopened, CommentCreated, CommentEdited, CommentDeleted,
	DiscussionCreated, DiscussionAnswered, DiscussionUnanswered, DiscussionClosed, DiscussionReopened,
	ConversationLocked, ConversationUnlocked, InteractionLimited, InteractionLifted,
	ContributorNew,
	ReviewRequested, ReviewRequestRemoved, ReviewSubmitted, ReviewDismissed, ConcernResolved,
	AssigneeAdded, AssigneeRemoved, LabelAdded, LabelRemoved,
	PackagePublished, PackageRetracted,
	FreezeCreated, FreezeEnded, FreezePassRequested, FreezePassDecided, ReleaseWithdrawn, ReleaseRestored, ReleaseEdited,
	TrunkCreated, TrunkClosed, TrunkLand, TrunkGreen, TrunkRed, MarkerCreated, MarkerMoved, MarkerDeleted,
	IssueTransferred, MilestoneClosed, MilestoneReopened, PlanCreated, PlanCompleted,
	ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened, ProposalAutoMergeCanceled, ReleasePublished, CheckReported, Deployment, EnvironmentLocked, EnvironmentUnlocked}

// swarmFeed es lo del enjambre que anota el Bridge: solo lo recogen los miembros. Un orquestador que no puede recibir un webhook
// lo aguarda con ?wait= en vez de mirar la cola una y otra vez. Con él van las integraciones que se pararon solas (pausas.go).
var swarmFeed = []string{QueueAdded, QueueExhausted, QueueTaken, QueueReleased, QueueRelayed, QueueFailed, QueueRemoved, QueueUnmatched, QueueCapped,
	QueueDrained, AgentStopped, AgentResumed, AgentContained, AgentStuck, QuestionAsked, QuestionAnswered, TaskFinished, TaskHeld,
	WebhookPaused, PushMirrorPaused}

// hubKinds son las clases del Hub que tienen un tipo público (TypeOfHubKind).
var hubKinds = []notify.Kind{notify.KindLand, notify.KindIncident, notify.KindIncidentClosed, notify.KindRevert, notify.KindConcern, notify.KindApproval, notify.KindDecision, notify.KindHistory,
	notify.KindStall, notify.KindStallOver}

// OnlyInFeed dice si una clase de `events` la anotó el Bridge (no es del Hub).
func OnlyInFeed(kind string) bool {
	return slices.Contains(feedTypes, kind) || slices.Contains(swarmFeed, kind) || hechos.Is(kind)
}

// FeedOnlyKinds son las clases que solo anota el Bridge.
func FeedOnlyKinds() []string { return slices.Concat(feedTypes, swarmFeed, hechos.Kinds, hechos.Quiet) }

// FeedKinds son las clases de `events` que se le pueden contar a quien pregunta. Una aprobación pendiente o decidida, los despliegues,
// lo del enjambre (cola, agentes, preguntas y atascos) y lo que se hizo con el proyecto (internal/hechos) son de los miembros.
func FeedKinds(member bool) []string {
	var out []string
	for _, k := range feedTypes {
		membersOnly := k == Deployment || k == EnvironmentLocked || k == EnvironmentUnlocked || k == FreezePassRequested || k == FreezePassDecided
		if !membersOnly || member {
			out = append(out, k)
		}
	}
	for _, k := range hubKinds {
		if member || k != notify.KindApproval && k != notify.KindDecision && k != notify.KindStall && k != notify.KindStallOver {
			out = append(out, string(k))
		}
	}
	if member {
		out = append(append(append(out, swarmFeed...), hechos.Kinds...), hechos.Quiet...)
	}
	return out
}

// TypeOfEventKind es el tipo público de una clase de `events`, sea del Hub o anotada por el Bridge.
func TypeOfEventKind(kind string) (string, bool) {
	if OnlyInFeed(kind) {
		return kind, true
	}
	return TypeOfHubKind(kind)
}

// feedData deja de `data` solo lo que no es texto de nadie. El título y el cuerpo nunca pasan; el motivo de cierre solo en un
// issue, donde es un valor fijo (el de una propuesta es de los miembros).
func feedData(typ string, d map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"number", "comment_id", "tx", "trunk", "name", "state", "prerelease", "tip", "scope", "duration_ms", "kind", "limit", "until", "release", "discussion", "verdict", "version", "who", "who_id", "who_kind", "label", "format", "changed", "tasks", "total"} {
		if v, ok := d[k]; ok {
			out[k] = v
		}
	}
	if typ == Deployment {
		for _, k := range []string{"id", "environment", "action", "rollback"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}
	if typ == FreezeCreated || typ == FreezeEnded { // el motivo es texto: se pide por GET …/freezes
		for _, k := range []string{"id", "trunk", "starts_at", "ends_at"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}
	if typ == FreezePassRequested || typ == FreezePassDecided {
		for _, k := range []string{"id", "freeze_id", "expires_at"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}
	if typ == EnvironmentLocked || typ == EnvironmentUnlocked { // el motivo es texto: se pide por la ficha del entorno
		if v, ok := d["environment"]; ok {
			out["environment"] = v
		}
	}
	if slices.Contains(swarmFeed, typ) { // identificadores, cifras y valores de listas fijas: nada de lo escrito
		for _, k := range []string{"id", "agent", "answered_by", "blocked", "issue", "reason", "outcome", "priority", "needs", "tries", "max_tries", "task",
			"done", "exhausted", "declared_tokens", "max_tokens", "minutes", "max_minutes", "released", "failures"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}
	if typ == TrunkCreated || typ == TrunkClosed { // nombres de troncos; el motivo es texto y se pide por el tronco
		for _, k := range []string{"origin", "grafted_to"} {
			if v, ok := d[k]; ok {
				out[k] = v
			}
		}
	}
	if typ == MilestoneClosed || typ == MilestoneReopened {
		if v, ok := d["id"]; ok {
			out["id"] = v
		}
	}
	// Los motivos de cierre y de bloqueo son de una lista fija, no texto de nadie.
	if typ == IssueClosed || typ == DiscussionClosed || typ == ConversationLocked {
		if v, ok := d["reason"]; ok {
			out["reason"] = v
		}
	}
	if sub, ok := d["subject"].(map[string]any); ok {
		out["subject"] = map[string]any{"kind": sub["kind"], "key": sub["key"]}
	}
	return out
}

// incidentPath es la página del incidente de principal que nombra el asunto («incidente 4»); sin número, Verificación.
func incidentPath(subject string) string {
	if n, err := strconv.ParseUint(strings.TrimPrefix(subject, "incidente "), 10, 63); err == nil && n > 0 {
		return "/incidentes/" + strconv.FormatUint(n, 10)
	}
	return "/verificacion"
}

// trunkFields son los campos de un incidente o de una reversión de un tronco que no es el principal (data["trunk"]): el
// tronco, el enlace a ese tronco y el identificador sin el nombre del tronco. nil en el principal y en lo demás.
func trunkFields(kind notify.Kind, subject string, data map[string]any, base string) map[string]any {
	trunk, _ := data["trunk"].(string)
	if trunk == "" {
		return nil
	}
	switch kind {
	case notify.KindIncident, notify.KindIncidentClosed:
		id := strings.TrimSuffix(subject, " en "+trunk)
		return map[string]any{"trunk": trunk, "id": id,
			"url": base + "/troncos?tronco=" + url.QueryEscape(trunk) + "#incidente-" + strings.TrimPrefix(id, "incidente ")}
	case notify.KindRevert:
		n, _ := data["revert_tx"].(float64)
		if n <= 0 {
			return nil
		}
		return map[string]any{"trunk": trunk, "revert_tx": uint64(n), "url": ui.TrunkChangeHref(base, trunk, uint64(n))}
	}
	return nil
}

// CompleteHubData añade a los datos de un evento del Hub lo que su webhook trae y allí no está con ese nombre: sin eso, quien
// recoge eventos no sabe de qué incidente, aprobación o reversión se habla ni dónde mirarlo. subject es el asunto del evento y
// base, la dirección del proyecto. No quita nada de lo que había.
func CompleteHubData(kind, subject string, tx *int64, data map[string]any, base string) (tell bool) {
	change := ""
	if tx != nil {
		change = fmt.Sprintf("/cambio/%d", *tx)
	}
	put := func(k string, v any) {
		if _, has := data[k]; !has {
			data[k] = v
		}
	}
	for k, v := range trunkFields(notify.Kind(kind), subject, data, base) {
		data[k] = v
	}
	switch notify.Kind(kind) {
	case notify.KindLand, notify.KindConcern:
		if tx != nil {
			put("tx", *tx)
			put("url", base+change)
		}
	case notify.KindHistory:
		put("url", base)
	case notify.KindStall, notify.KindStallOver:
		put("url", base+"/enjambre")
	case notify.KindIncident, notify.KindIncidentClosed:
		put("id", subject)
		put("url", base+incidentPath(subject))
	case notify.KindRevert:
		if reverted, has := data["revierte"]; has {
			data["tx"] = reverted // como en el webhook: el revertido; el que revierte es revert_tx
		}
		if tx != nil {
			put("revert_tx", *tx)
			put("url", base+change)
		}
	case notify.KindApproval:
		id := subject
		if trunk, _ := data["tronco"].(string); trunk != "" { // cada tronco numera las suyas
			id, _ = data["aprobacion"].(string)
			put("trunk", trunk)
		}
		put("id", id)
		put("url", base+"/aprobaciones")
	case notify.KindDecision:
		// Con esta clase van también avisos que no son de una aprobación (sin `estado`): esos no se cuentan.
		state, _ := data["estado"].(string)
		if state == "" {
			return false
		}
		if data["retirada"] == true {
			state = "withdrawn"
		}
		trunk, id, other := strings.Cut(subject, ":") // approvals.Subject
		if other {
			put("trunk", trunk)
		} else {
			id = subject
		}
		put("id", id)
		put("state", state)
		if by, _ := data["decidio"].(string); by != "" {
			put("by", by)
		}
		if tx != nil {
			put("tx", *tx)
		}
		put("url", base+"/aprobaciones")
	}
	return true
}

// record anota un evento para recogerlo. De quien lo hizo se guarda la cuenta, no el nombre (se resuelve al leer: una cuenta
// borrada sale con su nombre anónimo); de la dirección, la parte que va detrás del proyecto (se rearma al leer, aunque cambie de
// nombre). Como Emit, nunca falla hacia quien emite.
func (b Bridge) record(ctx context.Context, ev Event, actor *uuid.UUID, tx uint64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	// El puente no trae la cuenta de quien publica una versión: se lee de ella, y así un bot puede saltarse lo suyo.
	if actor == nil && ev.Type == ReleasePublished {
		tag, _ := ev.Data["name"].(string)
		if r, err := b.S.q.GetRelease(ctx, store.GetReleaseParams{ProjectID: ev.Project.ID, Lower: tag}); err == nil {
			actor = r.CreatedByID
		}
	}
	data := feedData(ev.Type, ev.Data)
	b.accountsForFeed(ctx, data)
	if actor != nil {
		data["actor_id"] = actor.String()
	}
	link, _ := ev.Data["url"].(string)
	path, inside := strings.CutPrefix(link, b.S.ProjectURL(ev.Org, ev.Project, ""))
	switch {
	// El enlace de un check lo escribe la CI, aunque empiece como los nuestros: no se guarda nada de él.
	case ev.Type != CheckReported && inside && strings.HasPrefix(path, "/"):
		data["path"] = path
	case tx > 0:
		data["path"] = fmt.Sprintf("/cambio/%d", tx)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		slog.Warn("eventos: no se pudo anotar", "tipo", ev.Type, "error", err)
		return
	}
	title := TypeLabel(ev.Type)
	if n, ok := data["number"]; ok {
		title += fmt.Sprintf(" #%v", n)
	}
	var at *int64
	if tx > 0 {
		v := int64(tx)
		at = &v
		title += fmt.Sprintf(" @%d", tx)
	}
	pid := ev.Project.ID
	dedupe := "feed:" + uuid.NewString()
	if ev.ID != uuid.Nil { // el que trae identidad propia se anota una sola vez
		dedupe = "feed:" + ev.ID.String()
	}
	if _, err := b.S.q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &pid, Kind: ev.Type, Tx: at, Title: title, Data: raw,
		DedupeKey: dedupe}); err != nil && !(ev.ID != uuid.Nil && errors.Is(err, pgx.ErrNoRows)) {
		slog.Warn("eventos: no se pudo anotar", "tipo", ev.Type, "proyecto", ev.Project.Slug, "error", err)
	}
}

// accountsForFeed cambia el nombre del agente, y de quien le respondió, por su cuenta (como forFeed con `who`). Un nombre sin
// cuenta de ese tipo se queda como está.
func (b Bridge) accountsForFeed(ctx context.Context, data map[string]any) {
	for _, k := range []string{"agent", "answered_by"} {
		name, ok := data[k].(string)
		if !ok {
			continue
		}
		u, err := b.S.q.GetUserByHandleLower(ctx, strings.ToLower(name))
		if err != nil || k == "agent" && u.Kind != "agent" {
			continue
		}
		delete(data, k)
		data[k+"_id"] = u.ID.String()
	}
}

// txOf lee el @N que traen los datos de un evento (0 si no trae).
func txOf(v any) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case int64:
		return uint64(max(n, 0))
	case int:
		return uint64(max(n, 0))
	case float64:
		return uint64(max(n, 0))
	}
	return 0
}
