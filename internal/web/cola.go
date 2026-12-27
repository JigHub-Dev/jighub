package web

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// queueRecentMax es cuántos lotes cerrados enseña la cola. jigd guarda esos mismos 50 en `queue.recent`: un lote más viejo ya no se
// puede enlazar desde la ficha de su cambio.
const queueRecentMax = 50

// loadQueue lee la cola de land. Es pequeña y la pantalla se sondea: se guarda unos segundos, y la señal en vivo la olvida
// (`dropLive`). El Enjambre y la ficha de un cambio la leen por aquí: una sola copia.
func (s *Server) loadQueue(ctx context.Context, p store.Project) (jigd.Queue, bool) {
	q, err := memo(s.cache, "queue:"+s.llave(ctx, p), 3*time.Second, func() (jigd.Queue, error) {
		return s.jd.Queue(ctx, p.JigdProject)
	})
	return q, err == nil
}

func (s *Server) queuePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.queueVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, vrevision.QueuePageView(vm))
	}
}

// queueFragment es lo que sondea la pantalla: solo la zona viva.
func (s *Server) queueFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.queueVM(w, r, ref, u)
	if ok {
		s.fragment(w, r, http.StatusOK, vrevision.QueueLive(vm))
	}
}

func (s *Server) queueVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vrevision.QueueVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "cola", textos.RevisionCompararColaDeLand.T(ctx), vbase.Crumb{Label: textos.RevisionCompararColaCorta.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return vrevision.QueueVM{}, false
	}
	s.touch(ref)
	vm := vrevision.QueueVM{Page: pg, Outsider: !s.isMember(ctx, ref.Project, u), StuckAfter: vbase.FmtDur(notify.StuckAfter.Milliseconds())}
	if vm.Outsider {
		// Quién espera, con qué tarea y quién chocó es trabajo sin terminar: solo para miembros (igual que el Enjambre).
		return vm, true
	}
	if q, ok := s.loadQueue(ctx, ref.Project); ok {
		vm.Has, vm.QueueView = true, queueView(q)
	}
	return vm, true
}

// queueView prepara la cola para la pantalla: el lote en curso, quién espera por orden, los últimos 50 lotes y sus números.
func queueView(q jigd.Queue) vrevision.QueueView {
	var v vrevision.QueueView
	stuck := notify.StuckAfter.Milliseconds()
	if r := q.Running; r != nil {
		v.Running = &vrevision.QueueRunningVM{ID: r.BatchID, Phase: r.Phase, Count: len(r.Members), Elapsed: vrevision.FmtMs(r.ElapsedMs), Stuck: r.ElapsedMs > stuck, Members: r.Members}
	}
	for i, w := range q.Waiting {
		v.Waiting = append(v.Waiting, vrevision.QueueWaitingVM{QueueWaiting: w, Pos: i + 1, Waited: vrevision.FmtMs(w.SinceMs), Stuck: w.SinceMs > stuck})
	}
	recent := q.Recent
	if len(recent) > queueRecentMax {
		recent = recent[:queueRecentMax]
	}
	for _, b := range recent {
		bv := vrevision.QueueBatchVM{QueueBatch: b, Anchor: vrevision.BatchAnchor(b.BatchID), Took: vrevision.FmtMs(b.TookMs), At: time.UnixMilli(b.StartedMs), Clean: b.Clean()}
		for _, m := range b.Members {
			if m.Outcome == "entered" {
				continue
			}
			bv.Problems = append(bv.Problems, vrevision.QueueProblem{Agent: m.Agent, Task: m.Task, Outcome: m.Outcome, Why: jigd.LandOutcomeWhy(m.Outcome)})
		}
		if len(bv.Problems) == 0 && !bv.Clean { // un lote rechazado entero sin miembros: que no quede mudo
			bv.Problems = append(bv.Problems, vrevision.QueueProblem{Outcome: b.Outcome, Why: jigd.LandOutcomeWhy(b.Outcome)})
		}
		v.Batches = append(v.Batches, bv)
	}
	v.Stats = queueStats(recent)
	return v
}

// queueStats cuenta los lotes que entraron limpios, el porcentaje que tuvo un choque y la duración mediana.
func queueStats(batches []jigd.QueueBatch) vrevision.QueueStats {
	st := vrevision.QueueStats{N: len(batches)}
	if st.N == 0 {
		return st
	}
	for _, b := range batches {
		if b.Clean() {
			st.Clean++
		}
		if b.Clashed() {
			st.WithClash++
		}
	}
	st.ClashPct = int(float64(st.WithClash)/float64(st.N)*100 + 0.5)
	st.Median = vrevision.FmtMs(jigd.MedianTookMs(batches))
	return st
}

// batchOf busca el lote de un cambio entre los últimos 50 de la cola. Solo para miembros: la cola no es pública.
func (s *Server) batchOf(ctx context.Context, ref vbase.ProjectRef, id int64) *vbase.BatchRef {
	q, ok := s.loadQueue(ctx, ref.Project)
	if !ok {
		return nil
	}
	recent := q.Recent
	if len(recent) > queueRecentMax {
		recent = recent[:queueRecentMax]
	}
	for _, b := range recent {
		if b.BatchID == id {
			return &vbase.BatchRef{Size: b.Size, Href: ref.Base() + "/cola#" + vrevision.BatchAnchor(id)}
		}
	}
	return nil
}
