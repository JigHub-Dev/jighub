package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"jighub/internal/blame"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// La autoría que salta los cambios de solo formato en la página de un archivo (internal/blame/skip.go;
// docs/diseno/AUTORIA-SIN-FORMATO.md). `?formato=ver` la enseña sin saltar nada.

// formatoVM es lo que la página dice de los cambios de la lista.
type formatoVM struct {
	Off    bool     // se pidió sin saltar
	Txs    []uint64 // cambios saltados en alguna línea
	Kept   []uint64 // de la lista y con líneas todavía
	Listed []uint64 // con Off: los de la lista que tienen líneas aquí
	Note   string
}

var errSkipBusy = errors.New("demasiados cálculos de autoría a la vez")

// skipFormat salta en lineTx (una entrada por línea de la vista de `data`, la versión vtx) los cambios que lista el proyecto en la
// punta del tronco. ok es false si no hay nada que saltar o no se pudo: entonces la autoría sale como la da jig.
func (s *Server) skipFormat(ctx context.Context, vm *FileVM, p store.Project, rel string, data []byte, vtx uint64, lineTx []uint64, renamed []string) (blame.Skipped, bool) {
	tip := vm.Ref.Tip
	ignored, err := memo(s.cache, fmt.Sprintf("autoria-lista:%s:%d", scopeKey(ctx, p), tip), forever, func() (map[uint64]bool, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return blame.ReadIgnored(cctx, s.jd, p.JigdProject, tip)
	})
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
	key := fmt.Sprintf("autoria-salto:%s:%d:%d:%s", scopeKey(ctx, p), tip, vtx, rel)
	res, err := memo(s.cache, key, forever, func() (blame.Skipped, error) {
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
		return blame.Skip(cctx, s.jd, p.JigdProject, blame.SkipInput{Path: rel, Renamed: renamed, Data: data, LineTx: lineTx, Ignored: ignored, View: true})
	})
	if err != nil || len(res.LineTx) != len(lineTx) {
		vm.Formato.Note = "Ahora no pudimos saltar los cambios de solo formato; la autoría sale sin saltarlos. Recarga para reintentar."
		return blame.Skipped{}, false
	}
	vm.Formato.Txs, vm.Formato.Kept = res.Txs, res.Kept
	return res, true
}

// formatoHref es la dirección del archivo con la autoría saltando (ver false) o sin saltar (ver true).
func (vm FileVM) formatoHref(ver bool) string {
	q := []string{}
	if ver {
		q = append(q, "formato=ver")
	}
	if vm.Source {
		q = append(q, "fuente=1")
	}
	if len(q) == 0 {
		return vm.L.File(vm.Path)
	}
	return vm.L.File(vm.Path) + "?" + strings.Join(q, "&")
}

// txList escribe «@3», «@3 y @5» o «@3, @5 y @9»; de más de ocho, cuántos quedan.
func txList(txs []uint64) string {
	const most = 8
	var names []string
	for _, tx := range txs[:min(len(txs), most)] {
		names = append(names, at(tx))
	}
	if n := len(txs) - most; n > 0 {
		return strings.Join(names, ", ") + " y " + plural(n, "cambio más", "cambios más")
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " y " + names[len(names)-1]
}

func skippedTitle(tx uint64) string { return "Se saltó " + at(tx) + " (solo formato)" }
