package histlineas

// Qué cambios son reversiones, para MoveInput.Reverted. La web y la API (con ella MCP y la terminal) lo leen de aquí, así la
// autoría por línea dice lo mismo a una persona y a un agente.

import (
	"context"
	"maps"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// RecordStore es de dónde salen las fichas de principal (store.Querier).
type RecordStore interface {
	GetTrunkRecords(ctx context.Context, arg store.GetTrunkRecordsParams) ([]store.TrunkIndex, error)
}

// Reverted es el MoveInput.Reverted de p: qué cambio revirtió tx, o 0 si no es una reversión. En principal sale del índice; known
// son las fichas que quien llama ya leyó (nil: se leen de una vez las de lineTx). En otro tronco, o si el cambio aún no está
// indexado, lo dice jig. El tronco lo pone ctx; los permisos los comprueba quien llama.
func Reverted(db RecordStore, jd *jigd.Client, p store.Project, lineTx []uint64, known map[int64]store.TrunkIndex) func(context.Context, uint64) (uint64, error) {
	recs := maps.Clone(known)
	read := func(ctx context.Context, txs []int64) error {
		rows, err := db.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: txs})
		for _, r := range rows {
			recs[r.Tx] = r
		}
		return err
	}
	return func(ctx context.Context, tx uint64) (uint64, error) {
		if jigd.TrunkOf(ctx) == "" { // el índice es el de principal
			if recs == nil {
				txs := make([]int64, len(lineTx))
				for i, t := range lineTx {
					txs[i] = int64(t)
				}
				slices.Sort(txs)
				recs = map[int64]store.TrunkIndex{}
				if err := read(ctx, slices.Compact(txs)); err != nil {
					recs = nil
					return 0, err
				}
			}
			if _, ok := recs[int64(tx)]; !ok {
				if err := read(ctx, []int64{int64(tx)}); err != nil {
					return 0, err
				}
			}
			if r, ok := recs[int64(tx)]; ok {
				if r.Kind != "revert" || r.OfTx == nil {
					return 0, nil
				}
				return uint64(*r.OfTx), nil
			}
		}
		log, err := jd.Log(ctx, p.JigdProject, tx, tx, 1)
		if err != nil {
			return 0, err
		}
		for _, r := range log.Records {
			if r.Tx == tx && r.IndexKind() == "revert" && r.Kind.Of != nil {
				return *r.Kind.Of, nil
			}
		}
		return 0, nil
	}
}
