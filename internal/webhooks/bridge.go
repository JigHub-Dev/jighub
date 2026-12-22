package webhooks

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/checks"
	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/notify"
	"jighub/internal/releases"
	"jighub/internal/store"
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

func (b Bridge) project(ctx context.Context, id uuid.UUID) (store.Organization, store.Project, bool) {
	p, err := b.S.q.ProjectByID(ctx, id)
	if err != nil {
		return store.Organization{}, p, false
	}
	o, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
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
	case notify.KindHistory:
		out.Type = HistoryUploaded
		out.Data = map[string]any{"from": data["from"], "to": data["to"], "url": u("")}
	case notify.KindIncident:
		out.Type = IncidentOpened
		out.Data = map[string]any{"id": ev.Subject, "summary": ev.Body, "tests": data["tests"], "suspects": data["suspects"], "url": u("/verificacion")}
	case notify.KindIncidentClosed:
		out.Type = IncidentClosed
		out.Data = map[string]any{"id": ev.Subject, "url": u("/verificacion")}
	case notify.KindRevert:
		out.Type = Revert
		out.Data = map[string]any{"tx": data["revierte"], "revert_tx": ev.Tx, "agent": ev.Actor, "motive": ev.Title, "summary": ev.Body, "url": u("/cambio/" + tx)}
	case notify.KindConcern:
		out.Type = ReviewConcern
		by, _ := data["by"].(string)
		out.Data = map[string]any{"tx": ev.Tx, "by": by, "text": ev.Body, "url": u("/cambio/" + tx)}
	case notify.KindApproval:
		out.Type = ApprovalPending
		out.Data = map[string]any{"id": ev.Subject, "agent": ev.Actor, "motive": ev.Body, "url": u("/aprobaciones")}
		if trunk, _ := data["tronco"].(string); trunk != "" { // cada tronco numera las suyas
			out.Data["id"], out.Data["trunk"] = data["aprobacion"], trunk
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
	issueData := func(extra map[string]any) map[string]any {
		d := map[string]any{"number": num(number), "title": title, "url": surl}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}
	switch {
	case o.Kind == "comment":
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
	case o.Subject.Kind == "issue" && o.Kind == "reopened":
		ev.Type = IssueReopened
		ev.Data = issueData(nil)
	case o.Subject.Kind == "proposal" && strings.HasPrefix(o.Kind, "proposal_"):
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
	default:
		return
	}
	b.withLabels(ctx, &ev, o.Subject.Kind, o.Subject.Key)
	b.record(ctx, ev, o.Actor.UserID, txOf(ev.Data["tx"]))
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
	b.record(ctx, ev, nil, txOf(rel.Tx))
	b.S.Emit(ctx, ev)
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
	b.S.Emit(ctx, Event{Org: org, Project: p, Type: kind, Actor: by, Data: data})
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
	b.record(ctx, ev, c.ReportedBy.ID, txOf(c.Tx))
	b.S.Emit(ctx, ev)
}

func num(k string) any {
	if n, err := strconv.Atoi(k); err == nil {
		return n
	}
	return k
}
