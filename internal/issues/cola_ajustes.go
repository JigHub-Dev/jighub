package issues

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Plazo y topes de la cola por proyecto, y el orden a mano (docs/diseno/COLA-DE-AGENTES.md). Las cifras las cambia una persona
// con los ajustes del proyecto, desde la web; el orden, quien pone y saca issues. Los permisos los deciden la web y la API.

const (
	QueueLeaseMaxHours = 168
	QueueAgentMax      = 30  // el mayor tope por agente que puede poner un proyecto
	QueueOwnerMax      = 150 // ídem, por responsable
	QueueTriesMax      = 10
)

// QueueMoves son los sitios a los que se mueve un issue de la cola.
var QueueMoves = []string{"arriba", "abajo", "primero"}

var (
	ErrQueueSettings = errors.New("el plazo va de 1 a 168 horas; por agente, de 1 a 30; por responsable, de 1 a 150; tomados en el proyecto y en la cola, de 1 a 500; intentos, de 1 a 10")
	ErrQueueMove     = errors.New("di hacia dónde: arriba, abajo o primero")
)

// QueueLimits son el plazo, en horas, y los topes de la cola de un proyecto.
type QueueLimits struct {
	Hours      int // plazo de lo tomado
	PerAgent   int // tomados a la vez por un agente
	PerOwner   int // tomados a la vez por los agentes de un mismo responsable
	PerProject int // tomados a la vez en el proyecto
	Max        int // issues en la cola
	Tries      int // intentos sin éxito antes de esperar a una persona
	// WaitOnClash: cuando solo queda lo que comparte carpetas con alguien, esperar (como mucho un plazo) en vez de repartirlo
	// avisando quién está (cola_choques.go).
	WaitOnClash bool
	// Pause es el reparto pausado; SetQueueLimits no lo toca (cola_pausa.go).
	Pause QueuePause
}

// DefaultQueueLimits son los de un proyecto que no los ha cambiado.
func DefaultQueueLimits() QueueLimits {
	return QueueLimits{Hours: int(QueueLease.Hours()), PerAgent: QueuePerAgent, PerOwner: QueuePerOwner, PerProject: QueuePerProject, Max: QueueMax, Tries: QueueMaxTries}
}

// Lease es el plazo de lo tomado.
func (l QueueLimits) Lease() time.Duration { return time.Duration(l.Hours) * time.Hour }

func (l QueueLimits) valid() bool {
	in := func(n, max int) bool { return n >= 1 && n <= max }
	return in(l.Hours, QueueLeaseMaxHours) && in(l.PerAgent, QueueAgentMax) && in(l.PerOwner, QueueOwnerMax) &&
		in(l.PerProject, QueueMax) && in(l.Max, QueueMax) && in(l.Tries, QueueTriesMax)
}

// QueueLimits son los que rigen en el proyecto.
func (s *Service) QueueLimits(ctx context.Context, p conv.Project) (QueueLimits, error) {
	return queueLimits(ctx, s.q, p.ID)
}

func queueLimits(ctx context.Context, q store.Querier, project uuid.UUID) (QueueLimits, error) {
	r, err := q.QueueSettings(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultQueueLimits(), nil
	}
	if err != nil {
		return QueueLimits{}, err
	}
	return QueueLimits{Hours: int(r.LeaseHours), PerAgent: int(r.PerAgent), PerOwner: int(r.PerOwner), PerProject: int(r.PerProject),
		Max: int(r.MaxQueued), Tries: int(r.MaxTries), WaitOnClash: r.ClashWait,
		Pause: QueuePause{At: r.PausedAt.Time, By: r.PausedHandle, Reason: claves.Redact(r.PauseReason)}}, nil
}

// SetQueueLimits guarda los del proyecto. Lo ya tomado conserva su plazo y nadie pierde lo que tiene por bajar un tope.
func (s *Service) SetQueueLimits(ctx context.Context, p conv.Project, l QueueLimits) error {
	if !l.valid() {
		return ErrQueueSettings
	}
	return s.q.QueueSettingsSet(ctx, store.QueueSettingsSetParams{ProjectID: p.ID, LeaseHours: int32(l.Hours), PerAgent: int32(l.PerAgent),
		PerOwner: int32(l.PerOwner), PerProject: int32(l.PerProject), MaxQueued: int32(l.Max), MaxTries: int32(l.Tries), ClashWait: l.WaitOnClash})
}

// MoveQueued cambia el puesto de un issue dentro de su prioridad: «arriba», «abajo» o «primero». Desde entonces los de esa
// prioridad salen en el orden que se ve; lo que entre después va al final. En el borde no hace nada.
func (s *Service) MoveQueued(ctx context.Context, p conv.Project, number int, to string) error {
	if !slices.Contains(QueueMoves, to) {
		return ErrQueueMove
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		rows, err := q.QueueOrder(ctx, store.QueueOrderParams{ProjectID: p.ID, IssueID: i.ID})
		if err != nil {
			return err
		}
		k := slices.IndexFunc(rows, func(r store.QueueOrderRow) bool { return r.IssueID == i.ID })
		if k < 0 {
			return ErrNotQueued
		}
		// Se salta lo tomado: la lista lo enseña aparte, así que moverse respecto a ello no se vería.
		j := 0
		switch to {
		case "arriba":
			for j = k - 1; j >= 0 && !rows[j].Free; j-- {
			}
		case "abajo":
			for j = k + 1; j < len(rows) && !rows[j].Free; j++ {
			}
		}
		if j < 0 || j >= len(rows) || j == k {
			return nil
		}
		ids := make([]uuid.UUID, len(rows))
		for n, r := range rows {
			ids[n] = r.IssueID
		}
		ids = slices.Insert(slices.Delete(ids, k, k+1), j, i.ID)
		for n, id := range ids {
			rank := int32(n + 1)
			if err := q.QueueSetRank(ctx, store.QueueSetRankParams{IssueID: id, ManualRank: &rank}); err != nil {
				return err
			}
		}
		return nil
	})
}
