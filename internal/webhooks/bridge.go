package webhooks

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/notify"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Bridge convierte lo que ya ocurre en jighub en eventos de webhook. Se conecta en tres sitios:
//
//   - como notify.Sink del Hub (lo que el Watcher saca del `events` de jig: lands, incidentes, reversiones, reparos, aprobaciones);
//   - como conv.Hook (issues, comentarios y propuestas);
//   - con VerifyRun, que el Watcher llama por cada corrida nueva del verificador (verde o rojo).
type Bridge struct {
	S    *Service
	Conv *conv.Service
	// Labels da las etiquetas del sujeto de un evento para el filtro por etiqueta de los webhooks. Sin él (o si la consulta
	// falla) el evento se entrega sin filtrar por etiqueta.
	Labels *labels.Service
	// Paths da los archivos de un @N de principal para el filtro por ruta (rutas.go). Sin él no se filtra.
	Paths func(ctx context.Context, p store.Project, tx uint64) ([]string, error)
	// Newcomers dice quién acaba de llegar a un proyecto (community.Service), para «contributor.new». nil: no se avisa.
	Newcomers Newcomers
	// Greet deja el saludo del proyecto a quien, siendo nuevo, acaba de abrir algo (web/saludo.go). nil: no se saluda.
	Greet func(ctx context.Context, org store.Organization, p store.Project, user uuid.UUID, kind, key string)
}

// withLabels rellena las etiquetas del sujeto (kind: land, issue o proposal; key: @N o número). Si no se pueden leer, marca
// LabelsUnknown: un fallo de la consulta no debe esconder un evento.
func (b Bridge) withLabels(ctx context.Context, ev *Event, kind, key string) {
	if b.Labels == nil || !labelable(ev.Type) {
		ev.LabelsUnknown = b.Labels == nil
		return
	}
	m, err := b.Labels.ForSubjects(ctx, conv.Project{ID: ev.Project.ID, OrgID: ev.Project.OrgID, Slug: ev.Project.Slug, OrgSlug: ev.Org.Slug}, kind, []string{key})
	if err != nil {
		slog.Debug("webhooks: no se pudieron leer las etiquetas del sujeto", "tipo", ev.Type, "error", err)
		ev.LabelsUnknown = true
		return
	}
	for _, l := range m[key] {
		ev.Labels = append(ev.Labels, l.Name)
		ev.Labels = append(ev.Labels, l.Formerly...) // el filtro que nombra la que se fusionó en ella sigue valiendo
	}
}

// project lee el proyecto de un aviso y su organización. Sin ellos el aviso no sale: queda en el registro.
func (b Bridge) project(ctx context.Context, id uuid.UUID) (store.Organization, store.Project, bool) {
	p, err := b.S.q.ProjectByID(ctx, id)
	if err != nil {
		slog.Warn("webhooks: no se avisa, no se pudo leer el proyecto", "proyecto", id, "error", err)
		return store.Organization{}, p, false
	}
	o, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Warn("webhooks: no se avisa, no se pudo leer la organización", "proyecto", p.Slug, "error", err)
		return o, p, false
	}
	return o, p, true
}

// Emit implementa notify.Sink.
func (b Bridge) Emit(ctx context.Context, ev store.Event) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if out, ok := b.convert(ctx, ev); ok {
		b.feed(ctx, ev, out)
		b.S.Emit(ctx, out)
	}
}

// detached suelta la petición: lo que se avisa ya pasó y que el cliente corte no puede perderlo.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
}

// feed anota lo del Hub que no tiene clase pública propia en `events` («issue abierto»), igual que OpenedIssue.
func (b Bridge) feed(ctx context.Context, ev store.Event, out Event) {
	if notify.Kind(ev.Kind) != notify.KindIssueOpened {
		return
	}
	var data map[string]any
	_ = json.Unmarshal(ev.Data, &data)
	var actor *uuid.UUID
	if raw, _ := data["actor_id"].(string); raw != "" {
		if id, err := uuid.Parse(raw); err == nil {
			actor = &id
		}
	}
	b.record(ctx, out, actor, 0)
}

// Record implementa notify.DurableSink: registra las entregas dentro de la transacción del reparto, que lleva ctx. Una
// consulta que falle deja la transacción inservible y el reparto se repite.
func (b Bridge) Record(ctx context.Context, ev store.Event) error {
	if out, ok := b.convert(ctx, ev); ok {
		b.feed(ctx, ev, out)
		return b.S.Record(ctx, out)
	}
	return nil
}

func (b Bridge) convert(ctx context.Context, ev store.Event) (Event, bool) {
	if ev.ProjectID == nil {
		return Event{}, false
	}
	org, p, ok := b.project(ctx, *ev.ProjectID)
	if !ok {
		return Event{}, false
	}
	var data map[string]any
	_ = json.Unmarshal(ev.Data, &data)
	tx := ""
	if ev.Tx != nil {
		tx = strconv.FormatInt(*ev.Tx, 10)
	}
	u := func(path string) string { return b.S.ProjectURL(org, p, path) }
	out := Event{Org: org, Project: p, Actor: ev.Actor, Data: map[string]any{}}
	switch notify.Kind(ev.Kind) {
	case notify.KindLand:
		out.Type = LandCreated
		out.Data = map[string]any{"tx": ev.Tx, "agent": ev.Actor, "motive": ev.Body, "task": ev.Task, "url": u("/cambio/" + tx)}
		b.withLabels(ctx, &out, "land", tx)
		b.withPaths(ctx, &out, p, ev.Tx)
	case notify.KindHistory:
		out.Type = HistoryUploaded
		out.Data = map[string]any{"from": data["from"], "to": data["to"], "url": u("")}
	case notify.KindIncident:
		out.Type = IncidentOpened
		out.Data = map[string]any{"id": ev.Subject, "summary": ev.Body, "tests": data["tests"], "suspects": data["suspects"], "url": u(incidentPath(ev.Subject))}
	case notify.KindIncidentClosed:
		out.Type = IncidentClosed
		out.Data = map[string]any{"id": ev.Subject, "url": u(incidentPath(ev.Subject))}
	case notify.KindStall:
		out.Type = SwarmStalled
		out.Data = map[string]any{"alert": data["alert"], "title": ev.Title, "detail": ev.Body, "since": data["since"], "url": u("/enjambre")}
	case notify.KindStallOver:
		out.Type = SwarmRecovered
		out.Data = map[string]any{"alert": data["alert"], "title": strings.TrimPrefix(ev.Title, "Ya pasó: "), "since": data["since"], "url": u("/enjambre")} // idioma: no
	case notify.KindRevert:
		out.Type = Revert
		out.Data = map[string]any{"tx": data["revierte"], "revert_tx": ev.Tx, "agent": ev.Actor, "motive": ev.Title, "summary": ev.Body, "url": u("/cambio/" + tx)}
		b.withPaths(ctx, &out, p, ev.Tx)
	case notify.KindConcern:
		out.Type = ReviewConcern
		by, _ := data["by"].(string)
		out.Data = map[string]any{"tx": ev.Tx, "by": by, "text": ev.Body, "url": u("/cambio/" + tx)}
		if trunk, _ := data["tronco"].(string); trunk == "" {
			b.withPaths(ctx, &out, p, ev.Tx)
		}
	case notify.KindApproval:
		out.Type = ApprovalPending
		out.Data = map[string]any{"id": ev.Subject, "agent": ev.Actor, "motive": ev.Body, "url": u("/aprobaciones")}
		if trunk, _ := data["tronco"].(string); trunk != "" { // cada tronco numera las suyas
			out.Data["id"], out.Data["trunk"] = data["aprobacion"], trunk
		}
	case notify.KindDecision:
		out.Type = ApprovalDecided
		out.Data = map[string]any{"agent": ev.Actor, "motive": ev.Body}
		if !CompleteHubData(ev.Kind, ev.Subject, ev.Tx, data, u("")) {
			return Event{}, false
		}
		for _, k := range []string{"id", "state", "by", "tx", "trunk", "url"} {
			if v, ok := data[k]; ok {
				out.Data[k] = v
			}
		}
	case notify.KindIssueOpened:
		number, _ := data["number"].(float64)
		issue, err := b.S.q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
		if err != nil {
			return Event{}, false // borrado antes de avisar
		}
		out.Type = IssueOpened
		out.Data = map[string]any{"number": int(number), "title": issue.Title, "kind": issue.Kind, "url": u("/issues/" + strconv.Itoa(int(number)))}
		ids, _ := data["labels"].([]any)
		var put []uuid.UUID
		for _, raw := range ids {
			s, _ := raw.(string)
			id, err := uuid.Parse(s)
			if err != nil {
				continue
			}
			if l, err := b.S.q.GetLabel(ctx, id); err != nil {
				out.LabelsUnknown = true
			} else {
				out.Labels = append(out.Labels, l.Name)
				put = append(put, id)
			}
		}
		if b.Labels != nil && len(put) > 0 {
			if former, err := b.Labels.FormerNames(ctx, p.ID, put); err != nil {
				out.LabelsUnknown = true
			} else {
				out.Labels = append(out.Labels, former...)
			}
		}
	default:
		return Event{}, false // menciones, propuestas (van por conv) y resúmenes no son eventos públicos
	}
	for k, v := range trunkFields(notify.Kind(ev.Kind), ev.Subject, data, u("")) {
		out.Data[k] = v
	}
	return out, true
}

// TypeOfHubKind dice qué tipo público de webhook corresponde a un evento del Hub (la API de eventos usa los mismos nombres).
func TypeOfHubKind(kind string) (string, bool) {
	switch notify.Kind(kind) {
	case notify.KindLand:
		return LandCreated, true
	case notify.KindHistory:
		return HistoryUploaded, true
	case notify.KindIncident:
		return IncidentOpened, true
	case notify.KindIncidentClosed:
		return IncidentClosed, true
	case notify.KindRevert:
		return Revert, true
	case notify.KindConcern:
		return ReviewConcern, true
	case notify.KindApproval:
		return ApprovalPending, true
	case notify.KindDecision:
		return ApprovalDecided, true
	case notify.KindStall:
		return SwarmStalled, true
	case notify.KindStallOver:
		return SwarmRecovered, true
	}
	return "", false
}

// VerifyRun avisa de una corrida del verificador: verde si salió bien, rojo si no.
func (b Bridge) VerifyRun(ctx context.Context, p store.Project, ok bool, scope string, tip uint64, durationMs int64) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return
	}
	typ := VerifyRed
	if ok {
		typ = VerifyGreen
	}
	ev := Event{Org: org, Project: p, Type: typ, Data: map[string]any{
		"tip": tip, "scope": scope, "duration_ms": durationMs, "url": b.S.ProjectURL(org, p, "/verificacion"),
	}}
	b.record(ctx, ev, nil, tip)
	b.S.Emit(ctx, ev)
}

// Hook implementa conv.Hook.
func (b Bridge) Hook(ctx context.Context, o conv.Occurrence) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if o.Kind == "cited" {
		b.cited(ctx, o)
		return
	}
	org, p, ok := b.project(ctx, o.Subject.Project.ID)
	if !ok {
		return
	}
	kind, known := b.Conv.KindOf(o.Subject.Kind)
	if !known {
		return
	}
	title := ""
	if kind.Title != nil {
		title = kind.Title(ctx, b.S.q, p.ID, o.Subject.Key)
	}
	surl := b.S.ProjectURL(org, p, kind.Path(o.Subject.Key))
	number := o.Subject.Key
	ev := Event{Org: org, Project: p, Actor: o.Actor.Name}
	// Quien mira `GET …/events` no lee quién cerró o bloqueó: eso es de quien recibe los webhooks.
	feedActor := o.Actor.UserID
	issueData := func(extra map[string]any) map[string]any {
		d := map[string]any{"number": num(number), "title": title, "url": surl}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}
	switch {
	case o.Kind == "locked" || o.Kind == "unlocked":
		if o.Subject.Kind == "discussion" && !b.discussionShown(ctx, p, o.Subject.Key) {
			return
		}
		d := map[string]any{"subject": map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key}, "url": surl}
		ev.Type = ConversationUnlocked
		if o.Kind == "locked" {
			ev.Type = ConversationLocked
			if reason, _ := o.Data["reason"].(string); reason != "" {
				d["reason"] = reason
			}
		}
		ev.Data, feedActor = d, nil
	case o.Subject.Kind == "discussion" && (o.Kind == conv.OccurredDiscussionClosed || o.Kind == conv.OccurredDiscussionReopened):
		n, err := strconv.Atoi(o.Subject.Key)
		if err != nil || !p.DiscussionsOn {
			return
		}
		d, err := b.S.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: p.ID, Number: int32(n)})
		if err != nil || d.Hidden {
			return
		}
		ev.Type = DiscussionReopened
		// El sujeto va para que `GET …/events` deje de enseñarlo si la discusión se oculta después.
		ev.Data = issueData(map[string]any{"subject": map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key}})
		if o.Kind == conv.OccurredDiscussionClosed {
			ev.Type = DiscussionClosed
			if d.CloseReason != nil && *d.CloseReason != "" {
				ev.Data["reason"] = *d.CloseReason
			}
		}
		feedActor = nil
	case o.Kind == conv.OccurredCommentEdited || o.Kind == conv.OccurredCommentDeleted:
		if o.CommentID == nil || o.Subject.Kind == "discussion" && !b.discussionShown(ctx, p, o.Subject.Key) {
			return
		}
		ev.Type = CommentEdited
		if o.Kind == conv.OccurredCommentDeleted {
			ev.Type = CommentDeleted
		}
		// Ni el texto ni el título. Quién lo tocó (puede ser de moderación) va en el webhook, no al recoger eventos.
		ev.Data = map[string]any{"subject": map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key}, "comment_id": o.CommentID.String(), "url": surl}
		feedActor = nil
	case o.Kind == "comment":
		if o.Subject.Kind == "discussion" && !b.discussionShown(ctx, p, o.Subject.Key) {
			return
		}
		ev.Type = CommentCreated
		d := map[string]any{"subject": map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key, "title": title}, "body": md.Excerpt(o.Body, 500), "url": surl}
		if o.CommentID != nil {
			d["comment_id"] = o.CommentID.String()
		}
		if b.S.listening(ctx, org.ID, p.ID) && hiddenMarkdown(o.Body) { // sobre el comentario entero: el extracto lo corta
			d["hidden_text"] = true
		}
		ev.Data = d
	case o.Subject.Kind == "issue" && o.Kind == "closed":
		ev.Type = IssueClosed
		reason, _ := o.Data["reason"].(string)
		ev.Data = issueData(map[string]any{"reason": reason})
	case o.Subject.Kind == "issue" && o.Kind == "transferred_out":
		ev.Type = IssueTransferred
		ev.Data = issueData(b.movedTo(ctx, p, o.Data))
	case o.Subject.Kind == "issue" && o.Kind == "reopened":
		ev.Type = IssueReopened
		ev.Data = issueData(nil)
	case o.Subject.Kind == "proposal" && strings.HasPrefix(o.Kind, "proposal_") && reviewType(o.Kind) == "": // las de revisión, más abajo
		switch o.Kind {
		case "proposal_opened":
			ev.Type = ProposalOpened
		case "proposal_updated":
			ev.Type = ProposalUpdated
		case "proposal_merged":
			ev.Type = ProposalMerged
		case "proposal_closed":
			ev.Type = ProposalClosed
		case "proposal_reopened":
			ev.Type = ProposalReopened
		case "proposal_automerge_off": // quién pidió o canceló la unión es de los miembros: al recoger eventos no va
			ev.Type, feedActor = ProposalAutoMergeCanceled, nil
		default:
			return
		}
		extra := map[string]any{}
		if tx, ok := o.Data["tx"]; ok {
			extra["tx"] = tx
		}
		if r, ok := o.Data["reason"]; ok {
			extra["reason"] = r
		}
		ev.Data = issueData(extra)
	case o.Subject.Kind == "discussion" && (o.Kind == conv.OccurredDiscussionOpened || o.Kind == "answer_marked" || o.Kind == "answer_unmarked"):
		n, err := strconv.Atoi(o.Subject.Key)
		if err != nil || !p.DiscussionsOn {
			return
		}
		d, err := b.S.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: p.ID, Number: int32(n)})
		if err != nil || d.Hidden {
			return
		}
		// El sujeto va para que `GET …/events` deje de enseñarlo si la discusión se oculta después.
		about := map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key}
		if o.Kind == "answer_marked" {
			ev.Type = DiscussionAnswered
			ev.Data = issueData(map[string]any{"comment_id": o.Data["comment_id"], "subject": about})
			break
		}
		if o.Kind == "answer_unmarked" {
			ev.Type = DiscussionUnanswered
			ev.Data = issueData(map[string]any{"subject": about})
			break
		}
		cat, err := b.S.q.GetDiscussionCategoryByID(ctx, d.CategoryID)
		if err != nil {
			slog.Debug("webhooks: sin categoría de la discusión", "error", err)
			return
		}
		ev.Type = DiscussionCreated
		ev.Data = issueData(map[string]any{"category": cat.Slug, "question": cat.Kind == "pregunta", "subject": about})
		if tag := b.releaseTag(ctx, d); tag != "" {
			ev.Data["release"] = tag
		}
	case reviewType(o.Kind) != "":
		ev.Type = reviewType(o.Kind)
		ev.Data = reviewData(o, title, surl)
	case triageType(o.Kind) != "":
		if o.Subject.Kind == "discussion" && !b.discussionShown(ctx, p, o.Subject.Key) {
			return
		}
		ev.Type = triageType(o.Kind)
		ev.Data = triageData(o, title, surl)
	default:
		return
	}
	b.withLabels(ctx, &ev, o.Subject.Kind, o.Subject.Key)
	if o.Subject.Kind == "proposal" {
		b.withProposalPaths(ctx, &ev, p, o.Subject.Key)
	}
	if ev.Type == LabelRemoved { // el sujeto ya no la lleva, y un webhook filtrado por ella tiene que enterarse
		if name, ok := o.Data["label"].(string); ok {
			ev.Labels = append(ev.Labels, name)
		}
	}
	b.record(ctx, b.forFeed(ctx, ev), feedActor, txOf(ev.Data["tx"]))
	b.S.Emit(ctx, ev)
	switch ev.Type {
	case CommentCreated:
		b.arrived(ctx, org, p, o.Actor, o.Subject.Kind, o.Subject.Key, surl, false)
	case ProposalOpened, DiscussionCreated:
		b.arrived(ctx, org, p, o.Actor, o.Subject.Kind, o.Subject.Key, surl, true)
	}
}

// reviewType es el evento de una entrada de revisión («» si no lo es). El reparo puesto no está: sale del Hub.
func reviewType(kind string) string {
	switch kind {
	case "review_requested", "proposal_review_requested":
		return ReviewRequested
	case "review_request_withdrawn", "proposal_review_request_removed":
		return ReviewRequestRemoved
	case "reviewed", "proposal_verdict":
		return ReviewSubmitted
	case "review_withdrawn", "proposal_verdict_withdrawn", "proposal_verdict_dismissed":
		return ReviewDismissed
	case "concern_resolved":
		return ConcernResolved
	}
	return ""
}

// reviewData no lleva la nota ni el motivo: se piden por su ruta.
func reviewData(o conv.Occurrence, title, link string) map[string]any {
	d := map[string]any{"subject": map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key}, "url": link}
	if o.Subject.Kind == "land" {
		d["tx"] = num(o.Subject.Key)
	} else {
		d["number"], d["title"] = num(o.Subject.Key), title
	}
	switch o.Kind {
	case "reviewed":
		d["verdict"] = "ok"
	case "review_requested", "proposal_review_requested", "review_request_withdrawn", "proposal_review_request_removed":
		d["who"], d["who_kind"] = o.Data["who"], o.Data["kind"]
	}
	for _, k := range []string{"verdict", "version"} {
		if v, ok := o.Data[k]; ok {
			d[k] = v
		}
	}
	return d
}

// triageType es el evento de un asignado o una etiqueta que se pone o se quita («» si no lo es).
func triageType(kind string) string {
	switch kind {
	case "assigned":
		return AssigneeAdded
	case "unassigned":
		return AssigneeRemoved
	case "labeled":
		return LabelAdded
	case "unlabeled":
		return LabelRemoved
	}
	return ""
}

func triageData(o conv.Occurrence, title, link string) map[string]any {
	d := map[string]any{"subject": map[string]any{"kind": o.Subject.Kind, "key": o.Subject.Key}, "url": link}
	if o.Subject.Kind == "land" {
		d["tx"] = num(o.Subject.Key)
	} else {
		d["number"], d["title"] = num(o.Subject.Key), title
	}
	if who, ok := o.Data["who"]; ok {
		d["who"] = who
		if kind, ok := o.Data["kind"]; ok {
			d["who_kind"] = kind
		}
	}
	if label, ok := o.Data["label"]; ok {
		d["label"] = label
	}
	return d
}

// forFeed cambia el nombre de `who` por su cuenta, que se resuelve al recoger: una cuenta borrada no deja su nombre en la
// actividad. Un agente sin cuenta se queda con su nombre.
func (b Bridge) forFeed(ctx context.Context, ev Event) Event {
	name, ok := ev.Data["who"].(string)
	if !ok {
		return ev
	}
	d := maps.Clone(ev.Data)
	if u, err := b.S.q.GetUserByHandleLower(ctx, strings.ToLower(name)); err == nil {
		delete(d, "who")
		d["who_id"] = u.ID.String()
	} else if d["who_kind"] != "agent" {
		delete(d, "who")
	}
	ev.Data = d
	return ev
}

// discussionShown dice si de esa discusión se puede contar algo: encendidas y no oculta.
func (b Bridge) discussionShown(ctx context.Context, p store.Project, key string) bool {
	n, err := strconv.Atoi(key)
	if err != nil || !p.DiscussionsOn {
		return false
	}
	d, err := b.S.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: p.ID, Number: int32(n)})
	return err == nil && !d.Hidden
}

// InteractionLimit avisa de que se puso (who no vacío) o se quitó el límite temporal de quién puede participar en p. No lleva
// el motivo ni quién moderó.
func (b Bridge) InteractionLimit(ctx context.Context, p store.Project, who string, until time.Time) {
	b.interactionLimit(ctx, p, who, until, "")
}

// OrgInteractionLimit es el mismo aviso cuando el límite es de toda la organización: sale en cada proyecto al que alcanza, con
// `scope` = organization.
func (b Bridge) OrgInteractionLimit(ctx context.Context, p store.Project, who string, until time.Time) {
	b.interactionLimit(ctx, p, who, until, "organization")
}

func (b Bridge) interactionLimit(ctx context.Context, p store.Project, who string, until time.Time, scope string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	ev := Event{Org: org, Project: full, Type: InteractionLifted, Data: map[string]any{"url": b.S.ProjectURL(org, full, "/contribuir")}}
	if who != "" {
		ev.Type = InteractionLimited
		ev.Data["limit"], ev.Data["until"] = who, until.UTC().Format(time.RFC3339)
	}
	if scope != "" {
		ev.Data["scope"] = scope
	}
	b.record(ctx, ev, nil, 0)
	b.S.Emit(ctx, ev)
}

// ReleasePublished avisa de una versión publicada.
func (b Bridge) ReleasePublished(ctx context.Context, p store.Project, rel releases.Release) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return
	}
	ev := Event{Org: org, Project: p, Type: ReleasePublished, Actor: rel.CreatedBy, Data: map[string]any{
		"name": rel.Tag, "title": rel.Title, "tx": rel.Tx, "prerelease": rel.Prerelease, "url": b.S.ProjectURL(org, p, "/versiones/"+rel.Tag),
	}}
	if p.DiscussionsOn {
		if d, err := b.S.q.GetReleaseDiscussion(ctx, store.GetReleaseDiscussionParams{ProjectID: p.ID, ReleaseID: rel.ID}); err == nil && !d.Hidden {
			ev.Data["discussion"] = int(d.Number)
		}
	}
	// El @N de una versión de otro tronco no es uno de principal: el evento no queda colgado de ningún cambio.
	var tx uint64
	if rel.OnPrincipal() {
		tx = rel.Tx
	} else {
		ev.Data["trunk"] = rel.Trunk
	}
	b.record(ctx, ev, nil, tx)
	b.S.Emit(ctx, ev)
}

// ReleaseWithdrawn avisa de una versión retirada o que vuelve a ofrecerse (releases.Service.OnWithdraw). El motivo solo va en
// el webhook: al recoger eventos se pide por la versión.
func (b Bridge) ReleaseWithdrawn(ctx context.Context, p store.Project, rel releases.Release, by string, restored bool) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return
	}
	ev := Event{Org: org, Project: p, Type: ReleaseWithdrawn, Actor: by, Data: map[string]any{
		"name": rel.Tag, "tx": rel.Tx, "reason": rel.WithdrawnReason, "url": b.S.ProjectURL(org, p, "/versiones/"+rel.Tag),
	}}
	if restored {
		ev.Type = ReleaseRestored
		delete(ev.Data, "reason")
	}
	var tx uint64 // como al publicarla: el @N de otro tronco no es uno de principal
	if rel.OnPrincipal() {
		tx = rel.Tx
	} else {
		ev.Data["trunk"] = rel.Trunk
	}
	var actor *uuid.UUID
	if u, err := b.S.q.GetUserByHandleLower(ctx, strings.ToLower(by)); err == nil {
		actor = &u.ID
	}
	b.record(ctx, ev, actor, tx)
	b.S.Emit(ctx, ev)
}

// ReleaseEdited avisa de que cambió una versión publicada (releases.Service.OnEdit). Las notas no van: se piden por la
// versión.
func (b Bridge) ReleaseEdited(ctx context.Context, p store.Project, rel releases.Release, by string, changed []string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return
	}
	ev := Event{Org: org, Project: p, Type: ReleaseEdited, Actor: by, Data: map[string]any{
		"name": rel.Tag, "title": rel.Title, "tx": rel.Tx, "prerelease": rel.Prerelease, "changed": changed, "url": b.S.ProjectURL(org, p, "/versiones/"+rel.Tag),
	}}
	var tx uint64 // como al publicarla: el @N de otro tronco no es uno de principal
	if rel.OnPrincipal() {
		tx = rel.Tx
	} else {
		ev.Data["trunk"] = rel.Trunk
	}
	var actor *uuid.UUID
	if u, err := b.S.q.GetUserByHandleLower(ctx, strings.ToLower(by)); err == nil {
		actor = &u.ID
	}
	b.record(ctx, ev, actor, tx)
	b.S.Emit(ctx, ev)
}

// TrunkChanged avisa de un tronco creado o cerrado, o de un marcador creado, movido o borrado (trunks.Service.OnChange). El
// motivo solo va en el webhook.
func (b Bridge) TrunkChanged(ctx context.Context, p store.Project, by string, c trunks.Change) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return
	}
	data := map[string]any{"name": c.Name}
	var tx uint64
	switch c.Type {
	case TrunkCreated, TrunkClosed:
		data["url"] = b.S.ProjectURL(org, p, "/troncos/ver?tronco="+url.QueryEscape(c.Name))
		if c.Origin != "" {
			data["origin"] = c.Origin
		}
		if c.GraftedTo != "" {
			data["grafted_to"] = c.GraftedTo
		}
	default:
		path := "/troncos"
		if c.Trunk != "" { // su @N no es uno de principal: el evento no queda colgado de ningún cambio
			path += "?tronco=" + url.QueryEscape(c.Trunk)
			data["trunk"] = c.Trunk
		} else {
			tx = c.Tx
		}
		data["url"] = b.S.ProjectURL(org, p, path)
		if c.Kind != "" {
			data["kind"] = c.Kind
		}
		if c.Tx > 0 {
			data["tx"] = c.Tx
		}
	}
	if c.Reason != "" {
		data["reason"] = c.Reason
	}
	ev := Event{Org: org, Project: p, Type: c.Type, Actor: by, Data: data}
	var actor *uuid.UUID
	if u, err := b.S.q.GetUserByHandleLower(ctx, strings.ToLower(by)); err == nil {
		actor = &u.ID
	}
	b.record(ctx, ev, actor, tx)
	b.S.Emit(ctx, ev)
}

// movedTo dice a dónde se trasladó un issue, solo si cualquiera puede leer ese proyecto: quien administra el webhook puede no
// verlo. Al recoger eventos no sale, que la actividad se queda y el destino puede dejar de ser público.
func (b Bridge) movedTo(ctx context.Context, from store.Project, data map[string]any) map[string]any {
	slug, _ := data["project"].(string)
	dst, err := b.S.q.GetProject(ctx, store.GetProjectParams{OrgID: from.OrgID, Slug: slug})
	if err != nil || dst.Visibility != authz.VisPublic || !authz.New(b.S.q).Can(ctx, authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(dst)) {
		return nil
	}
	org, err := b.S.q.OrgByID(ctx, dst.OrgID)
	if err != nil {
		return nil
	}
	return map[string]any{"moved_to": org.Slug + "/" + dst.Slug, "moved_number": data["n"]}
}

// MilestoneChanged avisa de un hito cerrado o reabierto (issues.Service.OnMilestone).
func (b Bridge) MilestoneChanged(ctx context.Context, p conv.Project, actor conv.Actor, id uuid.UUID, title string, open bool) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	ev := Event{Org: org, Project: full, Type: MilestoneClosed, Actor: actor.Name, Data: map[string]any{
		"id": id.String(), "title": title, "url": b.S.ProjectURL(org, full, "/hitos/"+id.String()),
	}}
	if open {
		ev.Type = MilestoneReopened
	}
	b.record(ctx, ev, actor.UserID, 0)
	b.S.Emit(ctx, ev)
}

// releaseTag es la etiqueta de la versión publicada de la que es la discusión; vacío si no es de ninguna.
func (b Bridge) releaseTag(ctx context.Context, d store.Discussion) string {
	if d.ReleaseID == nil {
		return ""
	}
	r, err := b.S.q.GetDiscussionRelease(ctx, d.ID)
	if err != nil || r.State != "published" {
		return ""
	}
	return r.Tag
}

// PackagePublished avisa de una versión de paquete publicada. name es «@organización/paquete».
func (b Bridge) PackagePublished(ctx context.Context, p store.Project, name, format, version string, tx uint64, by string) {
	b.packageEvent(ctx, p, PackagePublished, name, format, by, map[string]any{"version": version, "tx": tx})
}

// PackageRetracted avisa de una versión de paquete retirada.
func (b Bridge) PackageRetracted(ctx context.Context, p store.Project, name, format, version, by string) {
	b.packageEvent(ctx, p, PackageRetracted, name, format, by, map[string]any{"version": version})
}

func (b Bridge) packageEvent(ctx context.Context, p store.Project, kind, name, format, by string, data map[string]any) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return
	}
	_, short, _ := strings.Cut(name, "/")
	data["name"], data["format"] = name, format
	data["url"] = b.S.ProjectURL(org, p, "/paquetes/"+format+"/"+short)
	ev := Event{Org: org, Project: p, Type: kind, Actor: by, Data: data}
	var actor *uuid.UUID
	if u, err := b.S.q.GetUserByHandleLower(ctx, strings.ToLower(by)); err == nil {
		actor = &u.ID
	}
	b.record(ctx, ev, actor, txOf(data["tx"]))
	b.S.Emit(ctx, ev)
}

// OpenedIssue avisa de un issue recién creado (conv no tiene entrada de línea de tiempo para «abierto»).
func (b Bridge) OpenedIssue(ctx context.Context, p conv.Project, actor conv.Actor, number int, title, kind string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	pr, err := b.S.q.ProjectByID(ctx, p.ID)
	if err != nil {
		return
	}
	org, err := b.S.q.OrgByID(ctx, pr.OrgID)
	if err != nil {
		slog.Debug("webhooks: sin organización", "error", err)
		return
	}
	ev := Event{Org: org, Project: pr, Type: IssueOpened, Actor: actor.Name, Data: map[string]any{
		"number": number, "title": title, "kind": kind, "url": b.S.ProjectURL(org, pr, "/issues/"+strconv.Itoa(number)),
	}}
	b.withLabels(ctx, &ev, "issue", strconv.Itoa(number))
	b.record(ctx, ev, actor.UserID, 0)
	b.S.Emit(ctx, ev)
}

// CheckReported avisa de que una CI reportó (o cambió) un check sobre un @N. `url` es el enlace de detalle de la CI si lo
// trae; si no, la página del cambio en jighub.
func (b Bridge) CheckReported(ctx context.Context, p store.Project, c checks.Check) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Debug("webhooks: sin organización", "error", err)
		return
	}
	link := c.URL
	if link == "" {
		link = b.S.ProjectURL(org, p, "/cambio/"+strconv.FormatUint(c.Tx, 10))
	}
	ev := Event{Org: org, Project: p, Type: CheckReported, Actor: c.ReportedBy.Name, Data: map[string]any{
		"tx": c.Tx, "name": c.Name, "state": c.State, "summary": c.Summary, "url": link,
	}}
	b.withLabels(ctx, &ev, "land", strconv.FormatUint(c.Tx, 10))
	tx := int64(c.Tx)
	b.withPaths(ctx, &ev, p, &tx)
	b.record(ctx, ev, c.ReportedBy.ID, txOf(c.Tx))
	b.S.Emit(ctx, ev)
}

func num(k string) any {
	if n, err := strconv.Atoi(k); err == nil {
		return n
	}
	return k
}
