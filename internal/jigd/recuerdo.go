package jigd

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// Lo que jig contestó de la verificación y la cola de un proyecto vale mientras su diario no se mueva. Con la marca de todos
// los diarios (DiaryMarks) en una sola pregunta, a jig solo se le vuelve a preguntar por lo que cambió.

const (
	keptFor = time.Minute // por si jig apunta el suceso antes de dejar escrito lo que cuenta, o al reiniciarse olvida sus lotes
	// Tope de lo guardado de cada operación, medido en JSON, haya los proyectos que haya. Uno solo no ocupa más de la octava parte.
	keptBytes    = 8 << 20
	keptOverhead = 256 // lo que cuesta una entrada aparte de lo que dice
)

type kept[T any] struct {
	mark DiaryMark
	at   time.Time
	size int
	v    T
}

type recall[T any] struct {
	mu    sync.Mutex
	m     map[string]kept[T]
	bytes int // la suma de size
	limit int // 0: keptBytes
}

// get da lo guardado de project a esa marca y, si no lo hay, lo que diga load; keep falso: no se guarda. Sin marca, o en otro
// tronco que el principal, se pregunta siempre.
func (r *recall[T]) get(ctx context.Context, project string, mark DiaryMark, load func() (v T, keep bool, err error)) (T, error) {
	if mark == (DiaryMark{}) || TrunkOf(ctx) != "" {
		v, _, err := load()
		return v, err
	}
	r.mu.Lock()
	e, ok := r.m[project]
	r.mu.Unlock()
	if ok && e.mark == mark && time.Since(e.at) < keptFor {
		return e.v, nil
	}
	at := time.Now()
	v, keep, err := load()
	if err != nil || !keep {
		return v, err
	}
	r.keep(project, kept[T]{mark: mark, at: at, v: v})
	return v, nil
}

// keep guarda e en lugar de lo que hubiera de project; si no cabe, echa las que haga falta, cualesquiera.
func (r *recall[T]) keep(project string, e kept[T]) {
	raw, err := json.Marshal(e.v)
	e.size = len(project) + len(raw) + keptOverhead
	r.mu.Lock()
	defer r.mu.Unlock()
	limit := r.limit
	if limit == 0 {
		limit = keptBytes
	}
	r.bytes -= r.m[project].size
	delete(r.m, project)
	if err != nil || e.size > limit/8 {
		return
	}
	for name, old := range r.m {
		if r.bytes+e.size <= limit {
			break
		}
		r.bytes -= old.size
		delete(r.m, name)
	}
	if r.m == nil {
		r.m = map[string]kept[T]{}
	}
	r.m[project] = e
	r.bytes += e.size
}

// VerifyFullAt es VerifyFull, guardado mientras el diario del proyecto siga en mark. Lo que devuelve lo comparten las
// peticiones: no se modifica.
func (c *Client) VerifyFullAt(ctx context.Context, project string, mark DiaryMark) (VerifyFull, error) {
	return c.verified.get(ctx, project, mark, func() (VerifyFull, bool, error) {
		v, err := c.VerifyFull(ctx, project)
		return v, true, err
	})
}

// QueueAt es Queue, guardada igual. Con un lote en marcha no se guarda: jig puede haberlo apuntado en el diario y no tenerlo
// todavía entre los terminados.
func (c *Client) QueueAt(ctx context.Context, project string, mark DiaryMark) (Queue, error) {
	return c.queued.get(ctx, project, mark, func() (Queue, bool, error) {
		q, err := c.Queue(ctx, project)
		return q, q.Running == nil, err
	})
}
