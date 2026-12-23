package issues

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/espera"
	"jighub/internal/store"
)

// Pausar el reparto de la cola de un proyecto (docs/diseno/COLA-DE-AGENTES.md, «Pausar el reparto»): nadie toma más, y quien ya
// tiene algo lo renueva, lo entrega o lo suelta como siempre. Es para dejar terminar antes de parar; parar el enjambre
// (internal/parada) además impide entrar cambios. Los permisos los deciden la web y la API.

const queuePauseMax = 200

// queuePausedWaiting es lo que dice de cada issue libre una cola con el reparto pausado; la espera lo reconoce por cómo empieza.
const queuePausedWaiting = espera.RepartoPausado + ": lo reanuda una persona"

var ErrQueuePauseReason = errors.New("el motivo de la pausa cabe en 200 caracteres")

// QueuePause es la pausa del reparto; el valor cero es que se reparte.
type QueuePause struct {
	At     time.Time
	By     string // quién lo pausó
	Reason string // texto suyo
}

// On dice si el reparto está pausado.
func (p QueuePause) On() bool { return !p.At.IsZero() }

// Text es lo que se le dice a quien pide trabajo.
func (p QueuePause) Text() string {
	out := "El reparto de la cola está pausado"
	if p.By != "" {
		out += " por " + p.By
	}
	if p.Reason != "" {
		out += " (" + strings.TrimSuffix(p.Reason, ".") + ")"
	}
	return out + ": no se reparte nada hasta que una persona lo reanude. Termina lo que tengas tomado."
}

// QueuePaused es el rechazo de Take con el reparto pausado.
type QueuePaused struct{ QueuePause }

func (e *QueuePaused) Error() string { return e.Text() }

// PauseQueue deja de repartir en el proyecto. changed es falso si ya estaba pausado: se queda quién y desde cuándo.
func (s *Service) PauseQueue(ctx context.Context, p conv.Project, by uuid.UUID, reason string) (changed bool, err error) {
	reason, _, err = attemptText(reason, queuePauseMax, ErrQueuePauseReason)
	if err != nil {
		return false, err
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// El mismo cierre que tomar: ninguna toma queda a medias de la pausa.
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		l, err := queueLimits(ctx, q, p.ID)
		if err != nil {
			return err
		}
		n, err := q.QueuePause(ctx, store.QueuePauseParams{ProjectID: p.ID, LeaseHours: int32(l.Hours), PerAgent: int32(l.PerAgent),
			PerOwner: int32(l.PerOwner), PerProject: int32(l.PerProject), MaxQueued: int32(l.Max), MaxTries: int32(l.Tries),
			Now: queueTime(s.Now()), ByUser: by, Reason: reason})
		changed = n > 0
		return err
	})
	return changed, err
}

// ResumeQueue vuelve a repartir. changed es falso si no estaba pausado.
func (s *Service) ResumeQueue(ctx context.Context, p conv.Project) (changed bool, err error) {
	n, err := s.q.QueueResume(ctx, p.ID)
	return n > 0, err
}
