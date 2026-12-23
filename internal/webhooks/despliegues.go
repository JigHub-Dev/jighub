package webhooks

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

// DeploymentChanged avisa de un despliegue pedido o que cambió de estado. No lleva la nota ni el enlace al registro: lo que
// alguien escribió se pide por la API, con los permisos de ese momento, y así el webhook y «recoger eventos» dan lo mismo.
func (b Bridge) DeploymentChanged(ctx context.Context, p store.Project, d deployments.Deployment, action, actor string, actorID uuid.UUID) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Debug("webhooks: sin organización", "error", err)
		return
	}
	ev := Event{Org: org, Project: p, Type: Deployment, Actor: actor, Data: map[string]any{
		"id": d.ID.String(), "environment": d.Environment, "action": action, "state": d.State, "tx": d.Tx, "rollback": d.Rollback,
		"url": b.S.ProjectURL(org, p, "/entornos/"+d.Environment),
	}}
	b.record(ctx, ev, &actorID, d.Tx)
	b.S.Emit(ctx, ev)
}

// EnvironmentLockChanged avisa de un entorno bloqueado o desbloqueado (deployments.Service.OnLock). El motivo solo va en el
// webhook: al recoger eventos se lee en la ficha del entorno.
func (b Bridge) EnvironmentLockChanged(ctx context.Context, p store.Project, environment string, locked bool, reason string, who deployments.Who) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Debug("webhooks: sin organización", "error", err)
		return
	}
	kind := EnvironmentUnlocked
	data := map[string]any{"environment": environment, "url": b.S.ProjectURL(org, p, "/entornos/"+environment)}
	if locked {
		kind, data["reason"] = EnvironmentLocked, reason
	}
	ev := Event{Org: org, Project: p, Type: kind, Actor: who.Actor.Handle, Data: data}
	actorID := who.Actor.ID
	b.record(ctx, ev, &actorID, 0)
	b.S.Emit(ctx, ev)
}

// summarizeDeployment es la línea de un despliegue en los formatos de chat.
func summarizeDeployment(s *Summary, d map[string]any, where string) {
	state := str(d, "state")
	s.Title = "@" + str(d, "tx") + " en " + str(d, "environment") + " de " + where + ": " + strings.ReplaceAll(state, "_", " ")
	switch state {
	case deployments.StateOK:
		s.Severity = "ok"
	case deployments.StateFailed, deployments.StateRejected, deployments.StateRequested:
		s.Severity = "warn"
	}
}
