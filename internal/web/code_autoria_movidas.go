package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"

	"jighub/internal/histlineas"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// La autoría que sigue el código movido (internal/histlineas/movidas.go): las líneas que un cambio trajo tal cual de otro sitio
// llevan a quien las escribió allí. Va después de saltar el solo formato; `movidas=ver` la enseña como la da jig.

var errMoveBusy = errors.New("demasiados cálculos de autoría a la vez")

// loneCR dice si data tiene un "\r" que no precede a "\n": la web parte ahí una línea y el diff de jig no.
func loneCR(data []byte) bool {
	return bytes.Count(data, []byte{'\r'}) != bytes.Count(data, []byte("\r\n"))
}

// followLines sigue en lineTx (una entrada por línea de data, la versión vtx) las líneas movidas. ok es false si no hay ninguna o
// no se pudo: entonces la autoría se queda como estaba.
func (s *Server) followLines(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string, data []byte, vtx uint64, lineTx []uint64, renamed []string) (histlineas.MoveResult, bool) {
	if vm.Movidas.Off || len(data) > histlineas.MaxFile || loneCR(data) {
		return histlineas.MoveResult{}, false
	}
	sum := fnv.New64a() // lineTx cambia con la lista de solo formato
	for _, tx := range lineTx {
		fmt.Fprint(sum, tx, ",")
	}
	key := fmt.Sprintf("autoria-movidas:%s:%d:%x:%s", s.ambito(ctx, p), vtx, sum.Sum64(), rel)
	res, err := memo(s.cache, key, forever, func() (histlineas.MoveResult, error) {
		cctx := context.WithoutCancel(ctx) // otra petición puede estar esperando lo mismo; FollowMoves pone su propio plazo
		release, ok := histlineas.MoveGate.Acquire(cctx)
		if !ok {
			return histlineas.MoveResult{}, errMoveBusy
		}
		defer release()
		_, free, err := tope.Heavy.Reserve(cctx, histlineas.MoveMemory)
		if err != nil {
			return histlineas.MoveResult{}, err
		}
		defer free()
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		return histlineas.FollowMoves(cctx, histlineas.Saved(cctx, s.q, s.jd, p), p.JigdProject, histlineas.MoveInput{Path: rel, Renamed: renamed, Lines: lines, LineTx: lineTx})
	})
	if err != nil || len(res.LineTx) != len(lineTx) {
		vm.Movidas.Note = "Ahora no pudimos seguir el código movido: esas líneas salen a nombre de quien las movió. Recarga para reintentar."
		return histlineas.MoveResult{}, false
	}
	if res.Cut {
		vm.Movidas.Note = "Seguir el código movido tardó demasiado: lo que faltó sale a nombre de quien lo movió. Recarga en un momento para reintentar."
	}
	if !res.Any() {
		return histlineas.MoveResult{}, false
	}
	seen := map[uint64]bool{}
	for _, o := range res.From {
		if o.By > 0 && !seen[o.By] {
			seen[o.By] = true
			vm.Movidas.Txs = append(vm.Movidas.Txs, o.By)
		}
	}
	return res, true
}
