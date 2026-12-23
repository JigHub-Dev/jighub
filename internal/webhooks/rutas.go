package webhooks

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// El filtro por ruta de un webhook y de GET …/events (docs/diseno/ENTERARSE-DE-CAMBIOS.md). Acota los avisos de cambios de
// principal (entró, revertido, comprobación, reparo) y los de propuestas (por sus archivos); lo demás llega igual. Los
// patrones son los de las zonas de jig: `*`, `?` y `**`, sin distinguir mayúsculas; `carpeta/` es todo lo de dentro.

// maxEventPaths: un cambio con más archivos que esto se entrega sin filtrar, para no guardar la lista en el trabajo.
const maxEventPaths = 2000

// CleanPaths deja un filtro como se guarda, o ErrPaths.
func CleanPaths(in []string) ([]string, error) {
	out := []string{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if strings.HasSuffix(p, "/") {
			p += "**"
		}
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	if len(out) > MaxPathFilters {
		return nil, ErrPaths
	}
	if _, err := autoria.CompileZone(out); err != nil {
		return nil, ErrPaths
	}
	return out, nil
}

// PathsMatch dice si con ese filtro se recibe un evento de algo que toca esos archivos. Sin filtro o sin lista, sí: no
// saberlo no puede esconder un aviso.
func PathsMatch(filter, changed []string) bool {
	if len(filter) == 0 || len(changed) == 0 {
		return true
	}
	patterns, err := autoria.CompileZone(filter)
	if err != nil {
		return true
	}
	for _, file := range changed {
		for _, z := range patterns {
			if z.Match(file) {
				return true
			}
		}
	}
	return false
}

// filtersByPath dice si algún webhook del proyecto o de su organización filtra por ruta.
func (b Bridge) filtersByPath(ctx context.Context, p store.Project) bool {
	hooks, err := b.S.q.ListWebhooksForEvent(ctx, store.ListWebhooksForEventParams{OrgID: p.OrgID, ProjectID: &p.ID})
	return err == nil && slices.ContainsFunc(hooks, func(h store.Webhook) bool { return len(h.Paths) > 0 })
}

// withProposalPaths rellena los archivos de la propuesta key, solo si algún webhook filtra por ruta.
func (b Bridge) withProposalPaths(ctx context.Context, ev *Event, p store.Project, key string) {
	n, err := strconv.ParseInt(key, 10, 32)
	if err != nil || !b.filtersByPath(ctx, p) {
		return
	}
	rows, err := b.S.q.ListProposalPathsByNumber(ctx, store.ListProposalPathsByNumberParams{ProjectID: p.ID, Number: int32(n), Lim: maxEventPaths + 1})
	if err != nil {
		slog.Debug("webhooks: no se pudieron leer los archivos de la propuesta", "tipo", ev.Type, "error", err)
		return
	}
	if len(rows) > maxEventPaths {
		return
	}
	for _, r := range rows {
		ev.Paths = append(ev.Paths, r.Path)
		if r.OldPath != "" && r.OldPath != r.Path {
			ev.Paths = append(ev.Paths, r.OldPath)
		}
	}
}

// withPaths rellena los archivos del @N, solo si algún webhook del proyecto o de su organización filtra por ruta.
func (b Bridge) withPaths(ctx context.Context, ev *Event, p store.Project, tx *int64) {
	if b.Paths == nil || tx == nil || *tx <= 0 || !b.filtersByPath(ctx, p) {
		return
	}
	paths, err := b.Paths(ctx, p, uint64(*tx))
	if err != nil {
		slog.Debug("webhooks: no se pudieron leer los archivos del cambio", "tipo", ev.Type, "error", err)
		return
	}
	if len(paths) <= maxEventPaths {
		ev.Paths = paths
	}
}
