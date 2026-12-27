package congelacion

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// La ventana de un solo tronco frena a `jig` dando `land:<tronco>` de los demás (internal/tokens/troncos.go), cuando jigd lo
// entiende. Lo que entra por jighub lo sigue frenando Frozen.

const trunkWindows = `SELECT w.id, w.project_id, p.org_id, w.trunk, w.starts_at, w.ends_at, w.reason, w.exempt,
  (SELECT s.reason FROM freeze_passes s WHERE s.window_id = w.id AND s.user_id = $1 AND s.expires_at > $2 ORDER BY s.expires_at DESC LIMIT 1)
FROM freeze_windows w JOIN projects p ON p.id = w.project_id
WHERE w.cancelled_at IS NULL AND w.ends_at > $2 AND w.starts_at <= $3 AND w.trunk <> '' AND w.project_id = $4
ORDER BY w.ends_at DESC`

// Troncos son los troncos congelados para actor: quien tiene un pase no se limita. Como Freno, cuenta la ventana que empieza
// antes de que caduque el token que se va a firmar.
func (s *Service) Troncos() tokens.ReglaDeTroncos {
	return func(ctx context.Context, actor authz.Actor, p store.Project, ahora time.Time) (*tokens.Troncos, error) {
		ctx = rls.Maintenance(ctx, "saber qué troncos están congelados para firmar un token") // idioma: no, motivo interno
		rows, err := s.db().Query(ctx, trunkWindows, actor.ID, ahora, ahora.Add(tokens.AccessTTL), p.ID)
		if err != nil {
			return nil, err
		}
		found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (match, error) {
			var m match
			err := r.Scan(&m.ID, &m.projectID, &m.orgID, &m.Trunk, &m.Starts, &m.Ends, &m.Reason, &m.Exempt, &m.pass)
			return m, err
		})
		if err != nil {
			return nil, err
		}
		out := tokens.Troncos{PuertaPropia: true}
		var said []string
		for _, m := range found {
			if !m.stops(actor) {
				continue
			}
			if !slices.Contains(out.Menos, m.Trunk) {
				out.Menos = append(out.Menos, m.Trunk)
			}
			said = append(said, m.message(actor, ahora).ES())
			if m.Ends.After(out.Hasta) {
				out.Hasta = m.Ends
			}
		}
		if len(out.Menos) == 0 {
			return nil, nil
		}
		out.Motivo = strings.Join(said, " ")
		return &out, nil
	}
}

// BlocksJig dice si una ventana de ese tronco ("" es todo el proyecto) frena además a `jig` desde otra máquina. La de un solo
// tronco, solo si jigd entiende `land:<tronco>`; si no se puede saber, no se promete.
func (s *Service) BlocksJig(ctx context.Context, trunk string) bool {
	if !s.ByNetwork {
		return false
	}
	if trunk == "" {
		return true
	}
	if s.TrunkScope == nil {
		return false
	}
	ok, err := s.TrunkScope(ctx)
	return err == nil && ok
}
