package webhooks

// Lo que entra y lo que verifica un tronco de versión, para quien arma la versión desde fuera (una CI). Lo llama el Watcher
// (live.Watcher.OnVersionLand y OnVersionRun): jighub no guarda índice de esos troncos.

import (
	"context"
	"log/slog"
	"net/url"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// VersionLand avisa de un cambio nuevo en un tronco de versión. El @K es de ese tronco.
func (b Bridge) VersionLand(ctx context.Context, p store.Project, trunk string, r jigd.Record) {
	b.version(ctx, p, TrunkLand, trunk, map[string]any{"tx": r.Tx, "agent": r.Agent, "motive": r.Motive, "task": r.Task})
}

// VersionRun avisa de una corrida del verificador en un tronco de versión.
func (b Bridge) VersionRun(ctx context.Context, p store.Project, trunk string, ok bool, scope string, tip uint64, durationMs int64) {
	typ := TrunkRed
	if ok {
		typ = TrunkGreen
	}
	b.version(ctx, p, typ, trunk, map[string]any{"tip": tip, "scope": scope, "duration_ms": durationMs})
}

func (b Bridge) version(ctx context.Context, p store.Project, typ, trunk string, data map[string]any) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, err := b.S.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		slog.Warn("webhooks: no se pudo avisar de un tronco de versión", "tipo", typ, "proyecto", p.Slug, "error", err)
		return
	}
	data["trunk"], data["url"] = trunk, b.S.ProjectURL(org, p, "/troncos/ver?tronco="+url.QueryEscape(trunk))
	ev := Event{Org: org, Project: p, Type: typ, Data: data}
	// Sin @N para la anotación: esa columna es de principal.
	b.record(ctx, ev, nil, 0)
	b.S.Emit(ctx, ev)
}
