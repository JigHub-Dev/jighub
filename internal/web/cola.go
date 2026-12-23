package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// queueRecentMax es cuántos lotes cerrados enseña la cola. jigd guarda esos mismos 50 en `queue.recent`: un lote más viejo ya no se
// puede enlazar desde la ficha de su cambio.
const queueRecentMax = 50

// QueueView es la cola de land ya preparada para dibujarla.
type QueueView struct {
	Running *QueueRunningVM
	Waiting []QueueWaitingVM
	Batches []QueueBatchVM
	Stats   QueueStats
}

// QueueRunningVM es el lote que se une ahora.
type QueueRunningVM struct {
	ID      int64
	Phase   string
	Count   int
	Elapsed string
	Stuck   bool
	Members []jigd.BatchMember
}

// QueueWaitingVM es un land que espera su turno; Pos empieza en 1.
type QueueWaitingVM struct {
	jigd.QueueWaiting
	Pos    int
	Waited string
	Stuck  bool
}

// QueueProblem es un miembro de un lote que no entró (o ya estaba), con la razón en una frase.
type QueueProblem struct {
	Agent   string
	Task    string
	Outcome string
	Why     string
}

// QueueBatchVM es un lote cerrado.
type QueueBatchVM struct {
	jigd.QueueBatch
	Anchor   string
	Took     string
	At       time.Time
	Clean    bool
	Problems []QueueProblem
}

// QueueStats resume los lotes cerrados que hay en `recent`.
type QueueStats struct {
	N         int // lotes contados
	Clean     int // entraron sin que ningún miembro chocara, fallara o fuera rechazado
	WithClash int // lotes con al menos un miembro que chocó
	ClashPct  int
	Median    string // duración mediana; "" si no hay lotes
}

// QueueVM es el dato de la pantalla Cola.
type QueueVM struct {
	Page
	Outsider bool
	Has      bool // jigd respondió a `queue`
	QueueView
	StuckAfter string
}

// loadQueue lee la cola de land. Es pequeña y la pantalla se sondea: se guarda unos segundos, y la señal en vivo la olvida
// (`dropLive`). El Enjambre y la ficha de un cambio la leen por aquí: una sola copia.
func (s *Server) loadQueue(ctx context.Context, p store.Project) (jigd.Queue, bool) {
	q, err := memo(s.cache, "queue:"+jigKey(p), 3*time.Second, func() (jigd.Queue, error) {
		return s.jd.Queue(ctx, p.JigdProject)
	})
	return q, err == nil
}

func (s *Server) queuePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.queueVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, queuePageView(vm))
	}
}

// queueFragment es lo que sondea la pantalla: solo la zona viva.
func (s *Server) queueFragment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.queueVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, queueLive(vm))
	}
}

func (s *Server) queueVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (QueueVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "cola", "Cola de land", Crumb{Label: "Cola"})
	if err != nil {
		s.jigdFail(w, r, err)
		return QueueVM{}, false
	}
	s.touch(ref)
	vm := QueueVM{Page: pg, Outsider: !s.isMember(ctx, ref.Project, u), StuckAfter: fmtDur(notify.StuckAfter.Milliseconds())}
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
func queueView(q jigd.Queue) QueueView {
	var v QueueView
	stuck := notify.StuckAfter.Milliseconds()
	if r := q.Running; r != nil {
		v.Running = &QueueRunningVM{ID: r.BatchID, Phase: r.Phase, Count: len(r.Members), Elapsed: fmtMs(r.ElapsedMs), Stuck: r.ElapsedMs > stuck, Members: r.Members}
	}
	for i, w := range q.Waiting {
		v.Waiting = append(v.Waiting, QueueWaitingVM{QueueWaiting: w, Pos: i + 1, Waited: fmtMs(w.SinceMs), Stuck: w.SinceMs > stuck})
	}
	recent := q.Recent
	if len(recent) > queueRecentMax {
		recent = recent[:queueRecentMax]
	}
	for _, b := range recent {
		bv := QueueBatchVM{QueueBatch: b, Anchor: batchAnchor(b.BatchID), Took: fmtMs(b.TookMs), At: time.UnixMilli(b.StartedMs), Clean: b.Clean()}
		for _, m := range b.Members {
			if m.Outcome == "entered" {
				continue
			}
			bv.Problems = append(bv.Problems, QueueProblem{Agent: m.Agent, Task: m.Task, Outcome: m.Outcome, Why: jigd.LandOutcomeWhy(m.Outcome)})
		}
		if len(bv.Problems) == 0 && !bv.Clean { // un lote rechazado entero sin miembros: que no quede mudo
			bv.Problems = append(bv.Problems, QueueProblem{Outcome: b.Outcome, Why: jigd.LandOutcomeWhy(b.Outcome)})
		}
		v.Batches = append(v.Batches, bv)
	}
	v.Stats = queueStats(recent)
	return v
}

func batchAnchor(id int64) string { return "lote-" + strconv.FormatInt(id, 10) }

// queueStats cuenta los lotes que entraron limpios, el porcentaje que tuvo un choque y la duración mediana.
func queueStats(batches []jigd.QueueBatch) QueueStats {
	st := QueueStats{N: len(batches)}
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
	st.Median = fmtMs(jigd.MedianTookMs(batches))
	return st
}

// fmtMs es fmtDur para lapsos cortos: los lotes duran milisegundos o pocos segundos.
func fmtMs(ms int64) string {
	switch {
	case ms < 0:
		ms = 0
		fallthrough
	case ms < 1000:
		return strconv.FormatInt(ms, 10) + " ms"
	case ms < 10000:
		return fmt.Sprintf("%d,%d s", ms/1000, ms%1000/100)
	}
	return fmtDur(ms)
}

// BatchRef es el lote de la cola en que entró un cambio, si sigue entre los recientes de jigd.
type BatchRef struct {
	Size int
	Href string
}

// batchOf busca el lote de un cambio entre los últimos 50 de la cola. Solo para miembros: la cola no es pública.
func (s *Server) batchOf(ctx context.Context, ref ProjectRef, id int64) *BatchRef {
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
			return &BatchRef{Size: b.Size, Href: ref.Base() + "/cola#" + batchAnchor(id)}
		}
	}
	return nil
}
