package web

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// trunkExtraSet devuelve los @N que cumplen los filtros de tarea y de ruta (nil si no hay ninguno de los dos). La ruta la
// resuelve jigd (`log` con path); la tarea, el índice. Se combinan por intersección con el filtro de etiquetas de la conversación.
// pathCut dice que la ruta tiene más cambios de los que se miraron; taskCut, el @N hasta el que no se llegó al mirar la tarea
// (0 si se miró toda), contando desde to hacia atrás.
func (s *Server) trunkExtraSet(ctx context.Context, ref vbase.ProjectRef, task, path string, to, tip uint64) (txs []int64, pathCut bool, taskCut uint64, err error) {
	var set []int64
	if task != "" {
		if to == 0 || to > tip {
			to = tip
		}
		txs, err := s.q.ListTrunkTxsByTask(ctx, store.ListTrunkTxsByTaskParams{ProjectID: ref.Project.ID, Task: task, Upto: int64(to), N: review.FilterWindow})
		if err != nil {
			return nil, false, 0, err
		}
		if len(txs) == review.FilterWindow {
			taskCut = uint64(txs[len(txs)-1]) - 1
		}
		set = append([]int64{}, txs...)
	}
	if path != "" {
		res, err := s.jd.LogFiltered(ctx, ref.Project.JigdProject, path, "", "", vcodigo.TrunkPathLimit)
		if err != nil {
			return nil, false, 0, err
		}
		pathCut = len(res.Records) >= vcodigo.TrunkPathLimit
		byPath := make([]int64, 0, len(res.Records))
		for _, r := range res.Records {
			byPath = append(byPath, int64(r.Tx))
		}
		// jig solo filtra por archivo: lo de una carpeta (también una que ya no está) lo sabe el índice de rutas.
		if _, errDir := s.jd.Tree(ctx, ref.Project.JigdProject, 0, path); errDir == nil || len(res.Records) == 0 {
			s.ensurePaths(ctx, ref.Project, tip)
			dirs, err := s.q.DirHistory(ctx, store.DirHistoryParams{ProjectID: ref.Project.ID, Column2: path + "/", Tx: int64(tip), Limit: vcodigo.TrunkPathLimit})
			if err != nil {
				return nil, false, 0, err
			}
			if len(dirs) > 0 {
				byPath, pathCut = byPath[:0], len(dirs) >= vcodigo.TrunkPathLimit
				for _, r := range dirs {
					byPath = append(byPath, r.Tx)
				}
			}
		}
		if set == nil {
			set = byPath
		} else {
			set = intersectTxs(set, byPath)
		}
	}
	return set, pathCut, taskCut, nil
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
func (s *Server) decorateTrunk(ctx context.Context, ref vbase.ProjectRef, st vbase.Status, tp *vbase.TrunkPage, task, path string) {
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
				r.Chain = textos.EnjambreAccesoTroncoRevierte.T(ctx, r.Tx, r.RevertOf)
			}
		case "revertido":
			r.Chain = textos.EnjambreAccesoTroncoRevertido.T(ctx, r.Tx, st.Reverts[r.Tx])
			if fix := s.fixOf(ctx, ref.Project, r.Tx); fix != 0 {
				r.Chain += textos.EnjambreAccesoTroncoArreglado.T(ctx, fix)
			}
		}
		if cover != 0 && r.Tx > cover && (r.State.Kind == "sin-probar" || r.State.Kind == "en-rojo") && !seenPending {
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
			tp.Tasks = append(tp.Tasks, vbase.Opt{Name: t.Task, Lands: t.Lands})
		}
	}
}

func trunkQuery(r *http.Request) (task, path string) {
	return strings.TrimSpace(r.URL.Query().Get("tarea")), strings.Trim(strings.TrimSpace(r.URL.Query().Get("ruta")), "/")
}
