package mcpsrv

// El sitio de un issue en la cola de agentes, como lo enseñan get_issue y list_queue. Lo que escribió quien lo tiene o lo
// soltó va como texto ajeno.

import (
	"strings"
	"time"
)

type queueSaved struct {
	Done      string `json:"done"`
	Remaining string `json:"remaining"`
	Where     string `json:"where"`
}

// queueEntry es el `queue` del detalle de un issue.
type queueEntry struct {
	Priority      string      `json:"priority"`
	Agent         string      `json:"agent"`
	ExpiresAt     *time.Time  `json:"expires_at"`
	Waiting       string      `json:"waiting"`
	NoAccess      []string    `json:"no_access"`
	ReleaseReason string      `json:"release_reason"`
	Tries         int         `json:"tries"`
	Exhausted     bool        `json:"exhausted"`
	Saved         *queueSaved `json:"saved"`
}

func (t *text) queueEntry(q *queueEntry) {
	if q == nil {
		return
	}
	t.line("En la cola de agentes, prioridad %s.", t.dice(t.inline(q.Priority, 20)))
	t.open()
	switch {
	case q.Agent != "" && q.ExpiresAt != nil:
		t.line("  lo tiene %s hasta %s", t.inline(q.Agent, 80), q.ExpiresAt.Format(time.RFC3339))
	case q.Waiting != "":
		t.line("  libre, pero no se reparte: %s", t.inline(q.Waiting, 300))
	default:
		t.line("  libre")
	}
	if len(q.NoAccess) > 0 {
		t.line("  asignado sin acceso al proyecto (no frena la cola): %s", t.inline(strings.Join(q.NoAccess, ", "), 300))
	}
	if q.Agent == "" && q.ReleaseReason != "" {
		t.line("  volvió a la cola: %s", t.inline(q.ReleaseReason, 200))
	}
	t.queueSaved(q.Saved)
	t.close()
	if q.Tries > 0 {
		t.line("  intentos sin éxito: %d (queue_history dice qué se probó)", q.Tries)
	}
}

// queueSaved es texto de quien lo tiene: se llama con el bloque ajeno ya abierto.
func (t *text) queueSaved(w *queueSaved) {
	if w == nil {
		return
	}
	for _, v := range [][2]string{{"lleva hecho", w.Done}, {"falta", w.Remaining}, {"va en", w.Where}} {
		if v[1] != "" {
			t.line("  %s: %s", t.dice(v[0]), t.inline(v[1], 500))
		}
	}
}
