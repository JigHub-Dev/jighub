package api

// «?path=» en GET …/events: el mismo filtro que el de un webhook (webhooks/rutas.go). Acota los cambios de principal (por lo
// que tocaron) y los eventos de propuestas (por sus archivos); lo demás sale igual, y lo que no se sabe qué tocó, también.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/webhooks"
)

const (
	// maxEventScan es cuántos eventos se leen de una vez con filtro, y maxEventScans cuántas veces seguidas sin que pase
	// ninguno antes de devolver la página vacía con su cursor.
	maxEventScan  = 200
	maxEventScans = 10
	// maxTouchedPaths es el tope del índice por cambio: uno que llega a él puede haber quedado cortado.
	maxTouchedPaths = 1000
	maxFilteredProp = 2000
)

type eventFilter struct {
	patterns  []string
	changes   map[int64][]string
	proposals map[int32][]string
}

// eventFilterOf es el filtro de una lista de rutas ya validada; nil si no hay.
func eventFilterOf(patterns []string) *eventFilter {
	if len(patterns) == 0 {
		return nil
	}
	return &eventFilter{patterns: patterns, changes: map[int64][]string{}, proposals: map[int32][]string{}}
}

// eventTouches dice de qué son las rutas de un evento: un cambio de principal, una propuesta o nada.
func eventTouches(typ string, tx *int64, data map[string]any) (change int64, proposal int32) {
	number := func(v any) int32 {
		switch n := v.(type) {
		case float64:
			return int32(n)
		case string:
			i, _ := strconv.ParseInt(n, 10, 32)
			return int32(i)
		}
		return 0
	}
	if sub, _ := data["subject"].(map[string]any); sub != nil && sub["kind"] == "proposal" {
		return 0, number(sub["key"])
	}
	if strings.HasPrefix(typ, "proposal.") {
		return 0, number(data["number"])
	}
	switch typ {
	case webhooks.LandCreated, webhooks.Revert, webhooks.ReviewConcern, webhooks.CheckReported:
		// Cada tronco numera lo suyo, y el índice de rutas es el de principal.
		if tx != nil && data["trunk"] == nil && data["tronco"] == nil {
			return *tx, 0
		}
	}
	return 0, 0
}

// keepEvent dice si un evento pasa el filtro.
func (a *API) keepEvent(ctx context.Context, p store.Project, f *eventFilter, typ string, tx *int64, raw []byte) (bool, error) {
	if f == nil {
		return true, nil
	}
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	change, proposal := eventTouches(typ, tx, data)
	var paths []string
	switch {
	case proposal > 0:
		known := false
		if paths, known = f.proposals[proposal]; !known {
			rows, err := a.d.Q.ListProposalPathsByNumber(ctx, store.ListProposalPathsByNumberParams{ProjectID: p.ID, Number: proposal, Lim: maxFilteredProp + 1})
			if err != nil {
				return false, err
			}
			if len(rows) <= maxFilteredProp {
				for _, r := range rows {
					paths = append(paths, r.Path)
					if r.OldPath != "" && r.OldPath != r.Path {
						paths = append(paths, r.OldPath)
					}
				}
			}
			f.proposals[proposal] = paths
		}
	case change > 0:
		known := false
		if paths, known = f.changes[change]; !known {
			var err error
			paths, err = a.d.Q.ListTxPaths(ctx, store.ListTxPathsParams{ProjectID: p.ID, Tx: change, Lim: maxTouchedPaths})
			if err != nil {
				return false, err
			}
			if len(paths) >= maxTouchedPaths {
				paths = nil
			}
			f.changes[change] = paths
		}
	}
	return webhooks.PathsMatch(f.patterns, paths), nil
}
