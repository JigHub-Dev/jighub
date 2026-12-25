package live

// La marca del diario: hasta dónde llega el de cada tronco de cada proyecto, que jig dice de todos en una sola pregunta. Con ella,
// al arrancar, al perder el cursor del flujo y en el repaso solo se lee entero el proyecto cuya marca no es la que ya se vio. Lo
// visto se guarda en la base cuando el proyecto queda leído y sin nada que dependa del reloj (saveSeen).
//
// Un jigd que no da la marca se lee como antes: todo entero, por turnos.

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"time"

	"github.com/google/uuid"

	"jighub/internal/backoff"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// deepEvery es cada cuánto se lee entero un proyecto aunque su marca no se mueva: lo que cambió fuera del diario.
const deepEvery = 24 * time.Hour

// savedSeen es lo que dejó guardado el proceso que leyó el proyecto por última vez.
type savedSeen struct {
	marks jigd.DiaryMarks
	by    string // su versión de jighub
}

// noise dice si un evento no mueve la marca.
func noise(ev jigd.Event) bool { return ev.Type == "access" || ev.Type == "folder_photo" }

// heardUpTo anota que el flujo trajo un evento. Con w.mu.
func (l *wake) heardUpTo(ev jigd.Event) {
	if ev.Type == "reset" { // no se sabe hasta dónde llega lo que falta
		l.seen = nil
		return
	}
	trunk := cmp.Or(ev.Trunk, jigd.Principal)
	if m, ok := l.seen[trunk]; ok && !noise(ev) && ev.Seq > m.Seq {
		m.Seq = ev.Seq
		l.seen[trunk] = m
	}
}

// upToDate dice si lo visto llega a las marcas de jig. Tras perder el hilo (unsure) tienen que ser las mismas: un jig restaurado de
// una copia vuelve atrás sin cambiar de época.
func (l *wake) upToDate(now jigd.DiaryMarks) bool {
	if l.seen == nil {
		return false
	}
	for trunk, m := range now {
		s, ok := l.seen[trunk]
		if !ok || s.Epoch != m.Epoch || s.Seq < m.Seq || l.unsure && s.Seq != m.Seq {
			return false
		}
	}
	return true
}

// check pide comprobar si a las filas que cumplan match les falta algo por leer.
func (w *Watcher) check(match func(id uuid.UUID) bool) {
	w.mu.Lock()
	for id, l := range w.wakes {
		if !match(id) {
			continue
		}
		if w.round == nil { // sin nadie que compare (Run), se lee
			l.ask(readAll, false)
		} else {
			l.unsure = true
		}
	}
	w.mu.Unlock()
	if w.round != nil {
		select {
		case w.round <- struct{}{}:
		default: // ya hay una comparación pedida
		}
	}
}

// checkAll es check de todas: pudo perderse algo de cualquiera, también una subida.
func (w *Watcher) checkAll() {
	w.check(func(uuid.UUID) bool { return true })
	if w.OnUpload != nil {
		w.OnUpload("")
	}
}

// recall carga lo que se dejó leído en la base. Si no se puede, se lee todo.
func (w *Watcher) recall(ctx context.Context) {
	saved := map[uuid.UUID]savedSeen{}
	rows, err := w.Q.ListDiaryMarks(ctx)
	if err != nil && ctx.Err() == nil {
		slog.Warn("vivo: no se pudo cargar hasta dónde se leyó cada proyecto; se leen todos", "error", err)
	}
	for _, r := range rows {
		var marks jigd.DiaryMarks
		if json.Unmarshal(r.Marks, &marks) == nil && marks != nil {
			saved[r.ProjectID] = savedSeen{marks, r.MarkedBy}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.saved = saved
	for id, l := range w.wakes {
		l.seen = saved[id].marks
		delete(saved, id)
	}
}

// remember pone en una fila recién apuntada lo que se dejó leído de ella; same dice si lo leyó esta misma versión de jighub.
func (w *Watcher) remember(id uuid.UUID) (same bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.saved[id]
	delete(w.saved, id)
	if l := w.wakes[id]; ok && l != nil {
		l.seen = s.marks
	}
	return ok && s.by == w.Version
}

// saveSeen guarda hasta dónde está leído un proyecto. Con algo que depende del reloj (alguien trabajando, una parada avisada, una
// cola que espera) no: tras un arranque hay que volver a mirarlo aunque el diario no se mueva.
func (w *Watcher) saveSeen(ctx context.Context, p store.Project, st *projState, seen jigd.DiaryMarks) {
	if seen == nil || st.owe != 0 || st.busy || !st.boardAt.IsZero() || !st.queueAt.IsZero() || !st.historyAt.IsZero() || maps.Equal(seen, st.saved) {
		return
	}
	raw, err := json.Marshal(seen)
	if err == nil {
		err = w.Q.SaveDiaryMarks(ctx, store.SaveDiaryMarksParams{ProjectID: p.ID, Marks: raw, MarkedBy: w.Version})
	}
	if err != nil { // solo cuesta leerlo otra vez en el próximo arranque
		slog.Warn("vivo: no se pudo guardar hasta dónde se leyó el proyecto", "proyecto", p.Slug, "error", err)
		return
	}
	st.saved = seen
}

// giveRounds compara las marcas al arrancar, cuando alguien lo pide y en cada repaso, hasta que termine el contexto.
func (w *Watcher) giveRounds(ctx context.Context) {
	every := reviewEvery
	if !w.JD.CanStream() { // por el socket solo se sigue el diario del principal
		every = reviewSocket
	}
	pulse := time.NewTicker(pulseEvery)
	defer pulse.Stop()
	fails, next := 0, time.Now().Add(every)
	for {
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-pulse.C:
			timer.Stop()
			w.confirm(ctx)
			continue
		case <-w.round:
			timer.Stop()
			if !backoff.Sleep(ctx, batchWait) { // junta los que se piden seguidos
				return
			}
		case <-timer.C:
		}
		all, offered, err := w.JD.DiaryMarks(ctx)
		if err != nil && ctx.Err() == nil {
			next = time.Now().Add(backoff.Delay(fails, retryBase, maxStepBackoff))
			if fails++; fails < 3 {
				continue
			}
			if logStreak(fails - 2) {
				slog.Warn("vivo: jig no dice hasta dónde llega cada diario; se lee cada proyecto entero", "error", err, "fallos_seguidos", fails)
			}
			offered = false
		} else {
			fails, next = 0, time.Now().Add(every)
		}
		w.compareDiaries(all, offered)
		w.confirm(ctx)
	}
}

// compareDiaries pide leer entero, por turnos, cada proyecto al que le falta algo. Sin marcas, los que lo tengan pendiente.
func (w *Watcher) compareDiaries(all map[string]jigd.DiaryMarks, offered bool) {
	w.marked.Store(offered)
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.wakes {
		marks, known := all[l.p.JigdProject]
		switch {
		case !offered && !l.unsure, offered && known && l.upToDate(marks):
		default:
			// Lo que entre desde aquí llega por el flujo, y lo leído no se guarda hasta que termine (take).
			l.seen = maps.Clone(marks)
			l.ask(readAll, false)
		}
		l.unsure = false
	}
}

// confirm dice de los proyectos sin leer en este proceso, porque su diario no se movió, que siguen como se dejaron. Los leídos lo
// dicen en su paso (pulseAt).
func (w *Watcher) confirm(ctx context.Context) {
	if w.OnStill == nil || w.Lider != nil && !w.Lider() || !w.marked.Load() || w.JD.CanStream() && !w.streaming.Load() {
		return
	}
	var ids []uuid.UUID
	w.mu.Lock()
	for id, l := range w.wakes {
		if st := w.state[id]; (st == nil || !st.lider) && l.seen != nil && !l.unsure && l.now.reads|l.later == 0 {
			ids = append(ids, id)
		}
	}
	w.mu.Unlock()
	if len(ids) > 0 {
		w.OnStill(ctx, ids)
	}
}

// IndexCurrent dice si el índice del tronco de un proyecto tiene ya todo lo que entró: el flujo está abierto y no queda nada por
// comprobar, por leer ni a medias. Falso es que no se sabe.
func (w *Watcher) IndexCurrent(project uuid.UUID) bool {
	if !w.streaming.Load() || w.Lider != nil && !w.Lider() {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	l, st := w.wakes[project], w.state[project]
	if l == nil || st != nil && !st.lider { // lo leído de suplente no pasa por el índice
		return false
	}
	return l.seen != nil && !l.unsure && !l.doing && l.now.reads|l.later == 0
}

// TellsUploads dice si jig está avisando de las subidas que empiezan y terminan (OnUpload).
func (w *Watcher) TellsUploads() bool { return w.marked.Load() && w.streaming.Load() }
