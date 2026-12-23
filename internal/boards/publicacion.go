package boards

import (
	"context"
	"log/slog"

	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// maxProjectsTold es a cuántos proyectos de un tablero se les apunta que cambió quién lo ve.
const maxProjectsTold = 100

// VisibilityChanged avisa a las dueñas de que cambió quién ve el tablero (from: cómo estaba; vacío si nació así) y, si se
// hizo público o dejó de serlo, lo apunta en la actividad de cada proyecto con issues en él. Se llama después del cambio.
func (s *Service) VisibilityChanged(ctx context.Context, b Board, from string, by authz.Actor) {
	if from == b.Visibility {
		return
	}
	ctx = rls.WithOrg(context.WithoutCancel(ctx), b.OrgID)
	hechos.AvisarTablero(ctx, s.q, b.OrgID, b.Number, by, from, b.Visibility)
	public := b.Visibility == authz.VisPublic
	if public == (from == authz.VisPublic) {
		return
	}
	kind := hechos.BoardUnpublished
	if public {
		kind = hechos.BoardPublished
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT p.id, p.org_id, p.slug FROM board_items i JOIN projects p ON p.id = i.project_id
		WHERE i.board_id = $1 LIMIT $2`, b.ID, maxProjectsTold)
	if err != nil {
		slog.WarnContext(ctx, "tableros: no se pudo apuntar la publicación en los proyectos", "error", err)
		return
	}
	var list []store.Project
	for rows.Next() {
		var p store.Project
		if err := rows.Scan(&p.ID, &p.OrgID, &p.Slug); err != nil {
			slog.WarnContext(ctx, "tableros: no se pudo apuntar la publicación en los proyectos", "error", err)
			break
		}
		list = append(list, p)
	}
	rows.Close()
	for _, p := range list {
		hechos.Anotar(ctx, s.q, p, kind, by, map[string]any{"number": b.Number})
	}
}
