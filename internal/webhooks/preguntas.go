package webhooks

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// QuestionChanged avisa de una pregunta de un agente hecha o respondida (issues.Service.OnQuestion); by es la cuenta que lo
// hizo. Las preguntas son de los miembros: se anota en `events` solo para ellos (swarmFeed), el comodín no lo incluye (Explicit) y
// no viaja nada de lo escrito (pregunta, opciones, ruta ni respuesta), así una entrega o un chat con gente de fuera no lo enseñan. Lo
// demás se pide por la API o se lee en la página, con los permisos de ese momento.
func (b Bridge) QuestionChanged(ctx context.Context, p conv.Project, x issues.Question, by uuid.UUID) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	var actor string
	if u, err := b.S.q.GetUser(ctx, by); err == nil {
		actor = u.Handle
	}
	data := map[string]any{"id": x.ID.String(), "agent": x.Agent, "blocked": x.Blocked, "state": x.State,
		"url": b.S.ProjectURL(org, full, "/preguntas#p-"+x.ID.String())}
	if x.Issue > 0 {
		data["issue"] = x.Issue
	}
	kind := QuestionAsked
	if x.State == issues.QuestionAnswered {
		kind = QuestionAnswered
		data["answered_by"] = actor
	}
	ev := Event{Org: org, Project: full, Type: kind, Actor: actor, Data: data}
	b.record(ctx, ev, &by, 0)
	b.S.Emit(ctx, ev)
}
