package live

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// stuckState son los avisos de cola atascada que este proceso tiene abiertos, por asunto («lote 1797…», «espera jig-02»).
type stuckState struct {
	open   map[string]bool
	unsent map[string]bool // de los abiertos, los que este proceso no publicó (cubiertos por el lote, o falló): aún pueden avisar
	set    bool            // ya se cerraron los avisos de lotes que terminaron antes de este arranque
}

// queueEvents lee la cola de land (`queue`, P4.3) y avisa de lo que se atasca.
func (w *Watcher) queueEvents(ctx context.Context, p store.Project, st *projState) error {
	q, err := w.JD.Queue(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	now := time.Now()
	st.queueAt = stuckAt(q, now)
	return w.stuckEvents(ctx, p, &st.stuck, q, now)
}

// stuckAt es cuándo estará atascado lo primero que se atasque de la cola; cero si no hay nada en marcha que no lo esté ya.
func stuckAt(q jigd.Queue, now time.Time) (at time.Time) {
	soonest := func(waitedMs int64) {
		left := notify.StuckAfter - time.Duration(waitedMs)*time.Millisecond
		if t := now.Add(left + time.Second); left >= 0 && (at.IsZero() || t.Before(at)) {
			at = t
		}
	}
	if q.Running != nil {
		soonest(q.Running.ElapsedMs)
	}
	for _, wt := range q.Waiting {
		soonest(wt.SinceMs)
	}
	return at
}

// stuckEvents publica un `atascado` una sola vez por lote en curso que lleva más de notify.StuckAfter, y por land que espera ese tiempo
// su turno, y cierra el aviso cuando el lote termina o el land sale de la espera.
//
// Si el lote en curso ya está atascado, su aviso nombra a quienes esperan detrás: no se publica además uno por cada uno de ellos (pero
// los que ya tenían aviso lo conservan hasta salir de la espera). La clave identifica el lote (`batch_id`) o el comienzo de la espera, no
// el momento en que se mira: reiniciar jighub no repite el aviso.
func (w *Watcher) stuckEvents(ctx context.Context, p store.Project, ss *stuckState, q jigd.Queue, now time.Time) (failed error) {
	limit := notify.StuckAfter.Milliseconds()
	cur, unsent := map[string]bool{}, map[string]bool{}
	told := func(subject string) bool { return ss.open[subject] && !ss.unsent[subject] }
	runningStuck := q.Running != nil && q.Running.ElapsedMs > limit
	if runningStuck {
		r := q.Running
		id := strconv.FormatInt(r.BatchID, 10)
		subject := "lote " + id
		cur[subject] = true
		var agents []string
		verified := map[string]any{} // agente -> quien jig comprobó que responde por él
		for _, m := range r.Members {
			agents = appendUnique(agents, m.Agent)
			if id := m.Responsible.VerifiedID(); id != "" {
				verified[m.Agent] = id
			}
		}
		for _, wt := range q.Waiting {
			agents = appendUnique(agents, wt.Agent)
			if id := wt.Responsible.VerifiedID(); id != "" {
				verified[wt.Agent] = id
			}
		}
		fase := "uniéndose"
		if r.Phase == "check" {
			fase = "compilando"
		}
		body := "Lote de " + plural(len(r.Members), "cambio", "cambios") + " de " + strings.Join(namesOf(r.Members), ", ") + ", " + fase + "."
		if n := len(q.Waiting); n > 0 {
			body += " " + plural(n, "land espera", "lands esperan") + " detrás."
		}
		if !told(subject) { // ya avisado por este proceso: no se publica en cada lectura
			if _, err := w.Hub.Publish(ctx, notify.Event{
				Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindStuck, Subject: subject,
				Title: "La cola de land de " + w.fullName(p) + " lleva " + duration(r.ElapsedMs/1000) + " con un lote " + fase,
				Body:  body, Href: w.base(p) + "/cola#lote-" + id, Data: map[string]any{"agents": agents, "verified": verified, "batch": r.BatchID, "phase": r.Phase},
				Key: fmt.Sprintf("atascado:%s:lote:%d", p.ID, r.BatchID),
			}); err != nil {
				failed = errors.Join(failed, fmt.Errorf("lote atascado %d: %w", r.BatchID, err))
				unsent[subject] = true
			}
		}
	}
	for _, wt := range q.Waiting {
		if wt.SinceMs <= limit {
			continue
		}
		subject := "espera " + wt.Folder
		cur[subject] = true
		if told(subject) {
			continue // ya se avisó de esta espera
		}
		if runningStuck {
			unsent[subject] = true // lo cubre el aviso del lote; si al terminar sigue esperando, se avisa
			continue
		}
		since := now.UnixMilli() - wt.SinceMs
		body := "Su tarea: " + short(wt.Task, 200) + "."
		if q.Running != nil {
			body += " Hay un lote en curso."
		} else {
			body += " No hay ningún lote en curso."
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindStuck, Actor: wt.Agent, Task: wt.Task, Subject: subject,
			Title: wt.Agent + " lleva más de " + duration(int64(notify.StuckAfter/time.Second)) + " esperando su turno en la cola de " + w.fullName(p),
			Body:  body, Href: w.base(p) + "/cola", Data: map[string]any{"agents": []string{wt.Agent}, "verified": map[string]any{wt.Agent: wt.Responsible.VerifiedID()}, "folder": wt.Folder},
			// Los milisegundos exactos bailan entre lecturas: se agrupan de 10 en 10 s para que sea la misma espera.
			Key: fmt.Sprintf("atascado:%s:espera:%s:%d", p.ID, wt.Folder, since/10000),
		}); err != nil {
			failed = errors.Join(failed, fmt.Errorf("espera atascada de %s: %w", wt.Folder, err)) // idioma: no: registro
			unsent[subject] = true
		}
	}
	if !ss.set {
		// Primera lectura de este proceso: lo que quedó abierto de un atasco que ya terminó se cierra.
		ss.set = true
		keep := make([]string, 0, len(cur))
		for k := range cur {
			keep = append(keep, k)
		}
		sort.Strings(keep)
		w.Hub.ResolveExcept(ctx, p, notify.KindStuck, keep)
	} else {
		for subject := range ss.open {
			if !cur[subject] {
				w.Hub.Resolve(ctx, p, notify.KindStuck, subject)
			}
		}
	}
	ss.open, ss.unsent = cur, unsent
	return failed
}

func namesOf(ms []jigd.BatchMember) []string {
	var out []string
	for _, m := range ms {
		out = appendUnique(out, m.Agent)
	}
	return out
}

func appendUnique(l []string, s string) []string {
	if s == "" {
		return l
	}
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}

func plural(n int, uno, varios string) string {
	if n == 1 {
		return "1 " + uno
	}
	return strconv.Itoa(n) + " " + varios
}
