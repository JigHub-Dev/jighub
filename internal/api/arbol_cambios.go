package api

// `GET …/tree?changes=true`: cada entrada de la carpeta con su último cambio (quién y por qué). jig ya dice el `@N` de cada
// entrada, así que sale de una sola consulta al índice del tronco, sea cual sea el tamaño de la carpeta. La lista de archivos
// de la web sigue siendo solo de nombres: esto es para quien lee por API, MCP y jh.

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"jighub/internal/claves"
	"jighub/internal/index"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

// maxEntryMotive es lo que va del motivo junto a cada entrada; el entero está en changes/{tx}.
const maxEntryMotive = 200

type entryChangeJSON struct {
	Tx         uint64     `json:"tx"`
	Kind       string     `json:"kind"` // import | land | revert
	Agent      string     `json:"agent"`
	Human      string     `json:"human,omitempty"`
	Motive     string     `json:"motive"`
	At         *time.Time `json:"at,omitempty"`
	signedJSON            // en lo unido desde una propuesta (firma.go)
}

// addLastChanges pone a cada entrada el cambio que la tocó por última vez. Lo que el índice todavía no tiene se queda sin él
// (last_tx sigue diciendo el @N).
func (a *API) addLastChanges(ctx context.Context, p store.Project, entries []entryJSON) error {
	seen := map[int64]bool{}
	var txs []int64
	for _, e := range entries {
		if tx := int64(e.LastTx); tx > 0 && !seen[tx] {
			seen[tx] = true
			txs = append(txs, tx)
		}
	}
	if len(txs) == 0 {
		return nil
	}
	read := func() ([]store.TrunkIndex, error) {
		return a.d.Q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: txs})
	}
	recs, err := read()
	if err != nil {
		return err
	}
	// Recién entrado el cambio, el índice puede no tenerlo todavía: se pone al día una vez.
	if len(recs) < len(txs) && a.t.JD != nil && p.JigdUnlinkedName == nil {
		cctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
		defer cancel()
		if _, _, err := index.Refresh(cctx, a.d.Q, a.t.JD, p); err != nil {
			slog.WarnContext(ctx, "api: índice del tronco sin poner al día", "proyecto", p.Slug, "error", err)
		} else if recs, err = read(); err != nil {
			return err
		}
	}
	byTx := make(map[uint64]*entryChangeJSON, len(recs))
	for _, r := range recs {
		c := &entryChangeJSON{Tx: uint64(r.Tx), Kind: r.Kind, Agent: r.Agent, Motive: firstRunes(claves.Redact(mensaje.Titulo(r.Motive)), maxEntryMotive)}
		if r.Human != nil {
			c.Human = *r.Human
		}
		if r.LandedAt.Valid {
			t := r.LandedAt.Time
			c.At = &t
		}
		byTx[c.Tx] = c
	}
	signRows(ctx, a, p.ID, slices.Collect(maps.Values(byTx)), func(c **entryChangeJSON) shown {
		return shown{(*c).Tx, &(*c).Agent, &(*c).Motive, &(*c).signedJSON}
	})
	for i := range entries {
		entries[i].LastChange = byTx[entries[i].LastTx]
	}
	return nil
}
