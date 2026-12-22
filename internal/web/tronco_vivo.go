package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"jighub/internal/store"
)

// Opt es una opción de filtro (una tarea) con cuántos lands tiene.
type Opt struct {
	Name  string
	Lands int64
}

// trunkPathLimit es cuántos cambios que tocan una ruta mira el filtro del tronco.
const trunkPathLimit = 200

// trunkExtraSet devuelve los @N que cumplen los filtros de tarea y de ruta (nil si no hay ninguno de los dos). La ruta la
// resuelve jigd (`log` con path); la tarea, el índice. Se combinan por intersección con el filtro de etiquetas de la conversación.
// pathCut dice que la ruta tiene más cambios de los que se miraron.
func (s *Server) trunkExtraSet(ctx context.Context, ref ProjectRef, task, path string) (txs []int64, pathCut bool, err error) {
	var set []int64
	if task != "" {
		txs, err := s.q.ListTrunkTxsByTask(ctx, store.ListTrunkTxsByTaskParams{ProjectID: ref.Project.ID, Task: task})
		if err != nil {
			return nil, false, err
		}
		set = append([]int64{}, txs...)
	}
	if path != "" {
		res, err := s.jd.LogFiltered(ctx, ref.Project.JigdProject, path, "", "", trunkPathLimit)
		if err != nil {
			return nil, false, err
		}
		pathCut = len(res.Records) >= trunkPathLimit
		byPath := make([]int64, 0, len(res.Records))
		for _, r := range res.Records {
			byPath = append(byPath, int64(r.Tx))
		}
		if set == nil {
			set = byPath
		} else {
			set = intersectTxs(set, byPath)
		}
	}
	return set, pathCut, nil
}

// intersectTxs es la intersección de dos listas de @N; nil en a significa «sin filtro» y devuelve b.
func intersectTxs(a, b []int64) []int64 {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	in := make(map[int64]bool, len(b))
	for _, x := range b {
		in[x] = true
	}
	out := []int64{}
	for _, x := range a {
		if in[x] {
			out = append(out, x)
		}
	}
	return out
}

// decorateTrunk pone a cada fila la cadena de reversión y reparte las marcas de la banda del verde: «sin probar» antes de la
// primera fila pendiente y «probado hasta aquí» en la primera cubierta por el verde. También rellena los filtros de tarea.
func (s *Server) decorateTrunk(ctx context.Context, ref ProjectRef, st Status, tp *TrunkPage, task, path string) {
	tp.Task, tp.Path = task, path
	cover := st.GreenFull
	if st.Green > cover {
		cover = st.Green
	}
	tp.Marks = map[int]string{}
	seenPending, seenGreen := false, false
	for i := range tp.Rows {
		r := &tp.Rows[i]
		switch r.State.Kind {
		case "reversion":
			if r.RevertOf != 0 {
				r.Chain = fmt.Sprintf("@%d revierte @%d", r.Tx, r.RevertOf)
			}
		case "revertido":
			r.Chain = fmt.Sprintf("@%d → revertido por @%d", r.Tx, st.Reverts[r.Tx])
			if fix := s.fixOf(ctx, ref.Project, r.Tx); fix != 0 {
				r.Chain += fmt.Sprintf(" → arreglado por @%d", fix)
			}
		}
		if cover != 0 && r.Tx > cover && r.State.Kind == "sin-probar" && !seenPending {
			seenPending = true
			tp.Marks[i] = "pendiente"
		}
		if cover != 0 && r.Tx <= cover && !seenGreen {
			seenGreen = true
			tp.Marks[i] = "verde"
		}
	}
	if tasks, err := s.q.ListTrunkTasks(ctx, ref.Project.ID); err == nil {
		for _, t := range tasks {
			tp.Tasks = append(tp.Tasks, Opt{t.Task, t.Lands})
		}
	}
}

// newerHref es el enlace a la página más nueva (sin filtros): la última página no lleva cursor.
func newerHref(base string, vm TrunkVM) string {
	if vm.Newer > vm.Status.Tip {
		return base + "/tronco"
	}
	return base + "/tronco?hasta=" + fmt.Sprint(vm.Newer)
}

func trunkQuery(r *http.Request) (task, path string) {
	return strings.TrimSpace(r.URL.Query().Get("tarea")), strings.Trim(strings.TrimSpace(r.URL.Query().Get("ruta")), "/")
}
