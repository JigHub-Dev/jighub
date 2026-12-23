package webhooks

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// cited avisa a los webhooks del proyecto citado. Va dentro de la transacción del texto (Record). Quien administra un webhook
// puede no leer a quien cita, así que solo sale algo cuando quien cita lo puede leer cualquiera.
func (b Bridge) cited(ctx context.Context, o conv.Occurrence) {
	target, _ := o.Data["target_project"].(uuid.UUID)
	kind, _ := o.Data["target_kind"].(string)
	key, _ := o.Data["target_key"].(string)
	org, p, ok := b.project(ctx, target)
	if !ok || !b.S.listening(ctx, org.ID, p.ID) {
		return
	}
	srcOrg, src, ok := b.project(ctx, o.Subject.Project.ID)
	if !ok || !b.anyoneReads(ctx, src, o.Subject.Kind) {
		return
	}
	from, known := b.Conv.KindOf(o.Subject.Kind)
	if !known || !b.shown(ctx, p.ID, kind, key, o) {
		return
	}
	to, known := b.Conv.KindOf(kind)
	if !known {
		return
	}
	data := map[string]any{"kind": kind, "key": key, "url": b.S.ProjectURL(org, p, to.Path(key)),
		"source_project": srcOrg.Slug + "/" + src.Slug, "source_kind": o.Subject.Kind, "source_key": o.Subject.Key,
		"source_url": b.S.ProjectURL(srcOrg, src, from.Path(o.Subject.Key))}
	actor := b.citer(ctx, src.ID, o, data)
	if err := b.S.Record(ctx, Event{Org: org, Project: p, Type: ProjectCited, Actor: actor, Data: data}); err != nil {
		slog.WarnContext(ctx, "webhooks: no se pudo avisar de una cita", "proyecto", p.Slug, "error", err)
	}
}

// anyoneReads dice si un asunto de esa clase en p lo lee alguien sin cuenta. Lo que no está en la lista no se cuenta.
func (b Bridge) anyoneReads(ctx context.Context, p store.Project, kind string) bool {
	switch {
	case kind == "land" || kind == "proposal":
	case kind == "issue" && !p.IssuesOff:
	case kind == "discussion" && p.DiscussionsOn:
	default:
		return false
	}
	return p.Visibility == authz.VisPublic && authz.New(b.S.q).Can(ctx, authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(p))
}

// shown dice si la cita es de las que se enseñan: ni un comentario oculto o pendiente ni una discusión oculta.
func (b Bridge) shown(ctx context.Context, target uuid.UUID, kind, key string, o conv.Occurrence) bool {
	refs, err := b.S.q.ListRefsTo(ctx, store.ListRefsToParams{TargetProjectID: target, TargetKind: kind, TargetKey: key})
	if err != nil {
		return false
	}
	for _, r := range refs {
		if r.ProjectID != o.Subject.Project.ID || r.SourceKind != o.Subject.Kind || r.SourceKey != o.Subject.Key {
			continue
		}
		if (r.CommentID == nil) == (o.CommentID == nil) && (r.CommentID == nil || *r.CommentID == *o.CommentID) {
			return true
		}
	}
	return false
}

// citer es quien escribió la cita; de un motivo de cambio, el agente con el que entró.
func (b Bridge) citer(ctx context.Context, source uuid.UUID, o conv.Occurrence, data map[string]any) string {
	name := o.Actor.Name
	if name == "" && o.Subject.Kind == "land" {
		tx, err := strconv.ParseInt(o.Subject.Key, 10, 64)
		if err != nil {
			return ""
		}
		r, err := b.S.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: source, Tx: tx})
		if err != nil || r.Agent == "" {
			return ""
		}
		data["agent"] = r.Agent
		return r.Agent
	}
	if o.Actor.Kind == "agent" {
		data["agent"] = name
	}
	if o.Actor.UserID == nil {
		return name
	}
	u, err := b.S.q.GetUser(ctx, *o.Actor.UserID)
	if err != nil || u.Kind != "agent" {
		return name
	}
	data["agent"] = u.Handle
	if u.ResponsibleUserID != nil {
		if who, err := b.S.q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
			data["responsible"] = who.Handle
		}
	}
	return name
}
