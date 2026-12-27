package web

import (
	"context"

	"jighub/internal/histlineas"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La autoría que sigue el código movido (internal/histlineas/movidas.go): las líneas que un cambio trajo tal cual de otro sitio
// llevan a quien las escribió allí, y las que una reversión devolvió, a quien las tenía antes. Va después de saltar el solo
// formato; `movidas=ver` la enseña como la da jig.

// markOrigin apunta en la línea de dónde vino: la devolvió una reversión o la movió un cambio.
func markOrigin(line *vbase.BlameLine, from histlineas.Origin) {
	switch {
	case from.Undid > 0:
		line.Restored, line.Undid = from.By, from.Undid
	case from.By > 0:
		line.MovedBy, line.MovedFrom, line.MovedLine = from.By, from.Path, from.Line
	}
}

// followLines sigue en lineTx (una entrada por línea de data, la versión vtx) las líneas movidas y las revertidas; recs son las
// fichas de los cambios de lineTx, y nil en otro tronco (allí las reversiones las dice jig); times, las horas de los tramos de
// jig, solo en otro tronco. ok es false si no hay ninguna o no
// se pudo: entonces la autoría se queda como estaba.
func (s *Server) followLines(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string, data []byte, vtx uint64, lineTx []uint64, renamed []string, times []int64, recs map[int64]store.TrunkIndex) (histlineas.MoveResult, bool) {
	if vm.Movidas.Off || !histlineas.Followable(data) {
		return histlineas.MoveResult{}, false
	}
	v := histlineas.Version{Path: rel, Tx: vtx, Renamed: renamed, LineTx: lineTx, Times: times}
	res, err := s.api.Followed().Follow(ctx, s.q, s.jd, p, v, func(context.Context) ([]byte, func(), error) { return data, nil, nil }, recs)
	if err != nil || len(res.LineTx) != len(lineTx) {
		vm.Movidas.Note = textos.RevisionAgentesMovidasNoSeguimos.T(ctx)
		return histlineas.MoveResult{}, false
	}
	if res.Cut {
		vm.Movidas.Note = textos.RevisionAgentesMovidasTardo.T(ctx)
	}
	if !res.Any() {
		return histlineas.MoveResult{}, false
	}
	seen := map[uint64]bool{}
	for _, o := range res.From {
		if o.By == 0 || seen[o.By] {
			continue
		}
		seen[o.By] = true
		if o.Undid > 0 {
			vm.Movidas.Undone = append(vm.Movidas.Undone, vbase.Revert{By: o.By, Undid: o.Undid})
		} else {
			vm.Movidas.Txs = append(vm.Movidas.Txs, o.By)
		}
	}
	return res, true
}
