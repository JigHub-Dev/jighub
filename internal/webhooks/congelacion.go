package webhooks

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/congelacion"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// FreezeChanged avisa de una ventana de congelación puesta o quitada (congelacion.Service.OnChange). Quién lo hizo solo va en el
// webhook: al recoger eventos no lo lee cualquiera, como en GET …/freezes, y allí tampoco va el motivo.
func (b Bridge) FreezeChanged(ctx context.Context, projectID uuid.UUID, w congelacion.Window, by string, ended bool) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, p, ok := b.project(ctx, projectID)
	if !ok {
		return
	}
	ctx = rls.WithOrg(ctx, org.ID) // la serie semanal llega como mantenimiento
	b.freezeEmit(ctx, org, p, w, by, ended)
}

// FreezePass avisa de un pase pedido, abierto, negado o retirado (congelacion.Service.OnPass). Quién lo decidió solo va en el
// webhook, y el motivo en ninguno.
func (b Bridge) FreezePass(ctx context.Context, projectID uuid.UUID, pass congelacion.PassEvent) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, p, ok := b.project(ctx, projectID)
	if !ok {
		return
	}
	ctx = rls.WithOrg(ctx, org.ID)
	kind := FreezePassRequested
	data := map[string]any{"id": pass.ID.String(), "freeze_id": pass.Window.String(), "who": pass.Handle, "url": b.S.ProjectURL(org, p, "/congelacion")}
	if pass.State != congelacion.PassAsked {
		kind = FreezePassDecided
		data["state"] = pass.State
		if !pass.Expires.IsZero() {
			data["expires_at"] = pass.Expires.UTC().Format(time.RFC3339)
		}
	}
	ev := Event{Org: org, Project: p, Type: kind, Actor: pass.By, Data: data}
	b.record(ctx, b.forFeed(ctx, ev), nil, 0)
	b.S.Emit(ctx, ev)
}

func (b Bridge) freezeEmit(ctx context.Context, org store.Organization, p store.Project, w congelacion.Window, by string, ended bool) {
	kind := FreezeCreated
	if ended {
		kind = FreezeEnded
	}
	ev := Event{Org: org, Project: p, Type: kind, Actor: by, Data: map[string]any{
		"id": w.ID.String(), "trunk": w.Trunk, "starts_at": w.Starts.UTC().Format(time.RFC3339), "ends_at": w.Ends.UTC().Format(time.RFC3339),
		"reason": w.Reason, "url": b.S.ProjectURL(org, p, "/congelacion"),
	}}
	b.record(ctx, ev, nil, 0)
	b.S.Emit(ctx, ev)
}
