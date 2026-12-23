package web

import (
	"context"
	"errors"
	"fmt"
	"time"

	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// La autoría que salta los cambios de solo formato en la página de un archivo (internal/blame/skip.go;
// docs/diseno/AUTORIA-SIN-FORMATO.md). `?formato=ver` la enseña sin saltar nada.

var errSkipBusy = errors.New("demasiados cálculos de autoría a la vez")

// skipFormat salta en lineTx (una entrada por línea de la vista de `data`, la versión vtx) los cambios que lista el proyecto en la
// punta del tronco. ok es false si no hay nada que saltar o no se pudo: entonces la autoría sale como la da jig.
func (s *Server) skipFormat(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string, data []byte, vtx uint64, lineTx []uint64, renamed []string) (blame.Skipped, bool) {
	tip := vm.Ref.Tip
	ignored, err := s.ignoredAt(ctx, p, tip)
	if err != nil {
		vm.Formato.Note = "No pudimos leer " + blame.IgnoreFile + ": la autoría sale sin saltar ningún cambio."
		return blame.Skipped{}, false
	}
	listed := blame.Touches(lineTx, ignored)
	if len(listed) == 0 {
		return blame.Skipped{}, false
	}
	if vm.Formato.Off {
		vm.Formato.Listed = listed
		return blame.Skipped{}, false
	}
	key := fmt.Sprintf("autoria-salto:%s:%d:%d:%s", s.ambito(ctx, p), tip, vtx, rel)
	res, err := s.skipMemo(ctx, p, key, blame.SkipInput{Path: rel, Renamed: renamed, Data: data, LineTx: lineTx, Ignored: ignored, View: true})
	if err != nil || len(res.LineTx) != len(lineTx) {
		vm.Formato.Note = "Ahora no pudimos saltar los cambios de solo formato; la autoría sale sin saltarlos. Recarga para reintentar."
		return blame.Skipped{}, false
	}
	vm.Formato.Txs, vm.Formato.Kept = res.Txs, res.Kept
	return res, true
}

// ignoredAt es la lista del proyecto tal como está en @tip, guardada en memoria.
func (s *Server) ignoredAt(ctx context.Context, p store.Project, tip uint64) (map[uint64]bool, error) {
	return memo(s.cache, fmt.Sprintf("autoria-lista:%s:%d", s.ambito(ctx, p), tip), forever, func() (map[uint64]bool, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return blame.ReadIgnored(cctx, s.jd, p.JigdProject, tip)
	})
}

// skipMemo calcula el salto con el turno y la memoria apartados, una vez por key.
func (s *Server) skipMemo(ctx context.Context, p store.Project, key string, in blame.SkipInput) (blame.Skipped, error) {
	return memo(s.cache, key, forever, func() (blame.Skipped, error) {
		cctx := context.WithoutCancel(ctx) // otra petición puede estar esperando lo mismo; Skip pone su propio plazo
		release, ok := blame.SkipGate.Acquire(cctx)
		if !ok {
			return blame.Skipped{}, errSkipBusy
		}
		defer release()
		_, free, err := tope.Heavy.Reserve(cctx, blame.SkipMemory)
		if err != nil {
			return blame.Skipped{}, err
		}
		defer free()
		return blame.Skip(cctx, s.jd, p.JigdProject, in)
	})
}

// ignored es la lista tal como está en la punta del tronco que se mira; vacía si no se puede leer.
func (s *Server) ignored(ctx context.Context, p store.Project) (map[uint64]bool, uint64) {
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		return nil, 0
	}
	list, err := s.ignoredAt(ctx, p, st.Tip)
	if err != nil {
		return nil, 0
	}
	return list, st.Tip
}

// skipLine dice quién había escrito lo que dice una línea de rel en @tx cuando la autoría se la da a un cambio de solo formato:
// el rango de jig de ese cambio anterior, su @N y el que se saltó. ok es false si no hay nada que saltar o no se pudo.
func (s *Server) skipLine(ctx context.Context, p store.Project, rel string, line int, tx uint64, br jigd.BlameResult) (rg jigd.BlameRange, from, skipped uint64, ok bool) {
	ignored, tip := s.ignored(ctx, p)
	lineTx := make([]uint64, br.Lines)
	info := map[uint64]jigd.BlameRange{}
	for _, r := range br.Ranges {
		if r.Tx == nil {
			continue
		}
		info[*r.Tx] = r
		for l := max(r.From, 1); l <= r.To && l <= br.Lines; l++ {
			lineTx[l-1] = *r.Tx
		}
	}
	if line < 1 || line > len(lineTx) || !ignored[lineTx[line-1]] {
		return
	}
	data, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, rel, blame.MaxSkipFile)
	if err != nil {
		return
	}
	key := fmt.Sprintf("autoria-salto-linea:%s:%d:%d:%s", s.ambito(ctx, p), tip, tx, rel)
	res, err := s.skipMemo(ctx, p, key, blame.SkipInput{Path: rel, Renamed: br.RenamedFrom, Data: data, LineTx: lineTx, Ignored: ignored})
	if err != nil || len(res.LineTx) != len(lineTx) || res.Skipped[line-1] == 0 {
		return
	}
	from = res.LineTx[line-1]
	if rg, ok = res.Info[from]; !ok {
		rg, ok = info[from]
	}
	return rg, from, res.Skipped[line-1], ok
}
