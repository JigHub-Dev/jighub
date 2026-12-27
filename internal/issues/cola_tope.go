package issues

// El tope de una tarea de la cola (docs/diseno/COLA-DE-AGENTES.md, «Tope por tarea»): para que una sola no se coma el
// presupuesto de la noche. Quien ordena la cola pone tokens declarados, minutos o los dos. Los tokens son los que dice el
// agente al renovar o soltar: jighub no los mide ni puede cortar su gasto; lo que hace es decírselo, avisar, no repartirla más
// y, si la entrada lo pide, quitársela contando un intento.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	QueueCapMaxTokens  = 1_000_000_000_000_000
	QueueCapMaxMinutes = 43200 // 30 días
)

// ErrQueueCap es un tope o unos tokens fuera de rango.
var ErrQueueCap = idioma.NuevoError(textos.IssuesETopeTarea)

// QueueCap es el tope de una tarea y lo que lleva, sumando todas las tomas desde que se puso.
type QueueCap struct {
	MaxTokens  int64
	MaxMinutes int
	TakeAway   bool          // al pasarse se le quita a quien la tenga y cuenta un intento
	Plan       bool          // lo heredan las tareas que cuelgan
	Tokens     int64         // declarados por quienes la tuvieron
	Elapsed    time.Duration // tiempo tomada
}

// Set dice si hay algún tope.
func (c QueueCap) Set() bool { return c.MaxTokens > 0 || c.MaxMinutes > 0 }

// Over dice si llegó a alguno.
func (c QueueCap) Over() bool {
	return c.MaxTokens > 0 && c.Tokens >= c.MaxTokens || c.MaxMinutes > 0 && c.Elapsed >= time.Duration(c.MaxMinutes)*time.Minute
}

// Minutes son los minutos enteros que lleva tomada.
func (c QueueCap) Minutes() int { return int(c.Elapsed / time.Minute) }

// Text es lo que lleva contra su tope; "" sin tope.
func (c QueueCap) Text() string { return c.TextIn(textos.IssuesEEspanol()) }

// TextIn es Text en el idioma de ctx.
func (c QueueCap) TextIn(ctx context.Context) string {
	var parts []string
	if c.MaxTokens > 0 {
		parts = append(parts, textos.IssuesETopeTokens.T(ctx, c.Tokens, c.MaxTokens))
	}
	if c.MaxMinutes > 0 {
		parts = append(parts, textos.IssuesETopeMinutos.T(ctx, c.Minutes(), c.MaxMinutes))
	}
	return strings.Join(parts, "; ")
}

// Advice es AdviceIn en español, que es lo que va en los campos de la API.
func (c QueueCap) Advice() string { return c.AdviceIn(textos.IssuesEEspanol()) }

// AdviceIn es qué tiene que hacer quien la tiene, en el idioma de ctx; "" sin tope.
func (c QueueCap) AdviceIn(ctx context.Context) string {
	if !c.Set() {
		return ""
	}
	out := textos.EncargoTopeDeclara.T(ctx)
	if c.Over() {
		out = textos.EncargoTopeLlego.T(ctx)
	}
	if c.TakeAway {
		out += " " + textos.EncargoTopeQuita.T(ctx)
	}
	return out
}

// NoticeIn es la línea del encargo en el idioma de ctx; "" sin tope.
func (c QueueCap) NoticeIn(ctx context.Context) string {
	if !c.Set() {
		return ""
	}
	return "\n" + textos.EncargoTope.T(ctx, c.TextIn(ctx), c.AdviceIn(ctx)) + "\n"
}

func capOf(maxTokens int64, maxMinutes int32, takeAway, plan bool, tokens, seconds int64) QueueCap {
	return QueueCap{MaxTokens: maxTokens, MaxMinutes: int(maxMinutes), TakeAway: takeAway, Plan: plan, Tokens: tokens,
		Elapsed: time.Duration(seconds) * time.Second}
}

func queueCapIn(ctx context.Context, q store.Querier, issue uuid.UUID, now time.Time) (QueueCap, error) {
	r, err := q.QueueCapGet(ctx, store.QueueCapGetParams{IssueID: issue, Now: queueTime(now)})
	if errors.Is(err, pgx.ErrNoRows) {
		return QueueCap{}, nil
	}
	if err != nil {
		return QueueCap{}, err
	}
	return capOf(r.MaxTokens, r.MaxMinutes, r.TakeAway, r.ForPlan, r.Tokens, r.Seconds), nil
}

// QueueCapOf es el tope del issue y lo que lleva; vacío sin tope.
func (s *Service) QueueCapOf(ctx context.Context, issue uuid.UUID) (QueueCap, error) {
	return queueCapIn(ctx, s.q, issue, s.Now())
}

// markCaps pone en cada issue de la lista su tope.
func markCaps(ctx context.Context, q store.Querier, project uuid.UUID, items []QueueItem, now time.Time) error {
	rows, err := q.QueueCapsIn(ctx, store.QueueCapsInParams{ProjectID: project, Now: queueTime(now)})
	if err != nil || len(rows) == 0 {
		return err
	}
	of := make(map[int]QueueCap, len(rows))
	for _, r := range rows {
		of[int(r.Number)] = capOf(r.MaxTokens, r.MaxMinutes, r.TakeAway, r.ForPlan, r.Tokens, r.Seconds)
	}
	for k := range items {
		items[k].Cap = of[items[k].Number]
	}
	return nil
}

// SetQueueCap pone, cambia o (con los dos a cero) quita el tope de un issue de la cola. Con in.Plan vale además para lo que
// cuelga de él: lo que ya esté en la cola y lo que se ponga después, aunque él no esté. Quién puede (quien ordena la cola) lo
// decide quien llama. Lo gastado no se toca.
func (s *Service) SetQueueCap(ctx context.Context, p conv.Project, number int, in QueueCap) error {
	if in.MaxTokens < 0 || in.MaxTokens > QueueCapMaxTokens || in.MaxMinutes < 0 || in.MaxMinutes > QueueCapMaxMinutes {
		return ErrQueueCap
	}
	var tasks []int
	if in.Plan {
		under, err := s.PlanNumbers(ctx, p, number)
		if err != nil {
			return err
		}
		for n := range under {
			if n != number {
				tasks = append(tasks, n)
			}
		}
		// En orden, para que dos a la vez bloqueen las filas igual.
		slices.Sort(tasks)
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return err
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		put := func(number int, plan, must bool) error {
			i, err := queueLock(ctx, q, p, number)
			if err != nil {
				return err
			}
			if !plan {
				_, err := q.QueueEntry(ctx, i.ID)
				if errors.Is(err, pgx.ErrNoRows) {
					if must {
						return ErrNotQueued
					}
					return nil
				}
				if err != nil {
					return err
				}
			}
			return q.QueueCapPut(ctx, store.QueueCapPutParams{IssueID: i.ID, ProjectID: p.ID, MaxTokens: in.MaxTokens,
				MaxMinutes: int32(in.MaxMinutes), TakeAway: in.TakeAway, ForPlan: plan})
		}
		if err := put(number, in.Plan, true); err != nil {
			return err
		}
		for _, n := range tasks {
			if err := put(n, false, false); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Bajarlo puede dejar algo ya pasado: se avisa (y se quita) ahora.
	return s.expireQueue(ctx, p)
}

// CapNow es cómo queda el tope de un issue tras renovar: aplica antes lo que toque (avisar, quitarla). held dice si quien lo
// tenía con el nombre agent lo sigue teniendo.
func (s *Service) CapNow(ctx context.Context, p conv.Project, number int, agent string) (c QueueCap, held bool, err error) {
	if err := s.expireQueue(ctx, p); err != nil {
		return c, false, err
	}
	i, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return c, false, err
	}
	if c, err = queueCapIn(ctx, s.q, i.ID, s.Now()); err != nil {
		return c, false, err
	}
	at, err := s.Queued(ctx, i.ID)
	return c, strings.EqualFold(at.Holder, agent), err
}

// capHit es una tarea que acaba de llegar a su tope.
type capHit struct {
	number     int
	agent      string // quién la tiene o tenía; "" si nadie
	cap        QueueCap
	released   bool
	unassigned string
	back       queueBack
}

// capsDue, dentro de la transacción de expireQueue, anota lo que llegó a su tope y quita lo que su entrada mande quitar. Con
// una propuesta en revisión no se quita: ya entregó.
func (s *Service) capsDue(ctx context.Context, q *store.Queries, p conv.Project, at time.Time, lease time.Duration) ([]capHit, error) {
	now := queueTime(at)
	rows, err := q.QueueCapsDue(ctx, store.QueueCapsDueParams{ProjectID: p.ID, Now: now})
	if err != nil {
		return nil, err
	}
	var out []capHit
	for _, r := range rows {
		h := capHit{number: int(r.Number), agent: r.Holder, cap: capOf(r.MaxTokens, r.MaxMinutes, r.TakeAway, false, r.Tokens, r.Seconds)}
		release := r.TakeAway && r.Holder != ""
		if release {
			keep, _, err := s.queueProposal(ctx, q, p, store.QueueExpiredRow{IssueID: r.IssueID, Number: r.Number, Holder: r.Holder,
				HolderUser: r.HolderUser, TakenAt: r.TakenAt}, at, lease)
			if err != nil {
				return nil, err
			}
			release = keep.IsZero()
		}
		tell := !r.ToldAt.Valid
		if tell {
			if err := q.QueueCapTold(ctx, store.QueueCapToldParams{IssueID: r.IssueID, Now: now}); err != nil {
				return nil, err
			}
		}
		if release {
			why := "se le quitó al pasar su tope: " + h.cap.Text()
			if err := q.QueueAttemptAdd(ctx, store.QueueAttemptAddParams{ProjectID: p.ID, IssueID: r.IssueID, Agent: r.Holder, Outcome: AttemptExpired,
				Why: why, Tried: r.ProgressDone, Remaining: r.ProgressRemaining, JigWhere: r.ProgressWhere, Hidden: r.ProgressHidden,
				TakenAt: r.TakenAt, EndedAt: now}); err != nil {
				return nil, err
			}
			if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: r.IssueID, ReleasedBy: "", Reason: "pasó su tope " + r.Holder, Now: now, Failed: true}); err != nil {
				return nil, err
			}
			h.released = true
			if h.back, err = queueBackOf(ctx, q, r.IssueID, queueBack{number: h.number, agent: r.Holder, what: "pasó su tope: lo tenía " + r.Holder, kind: MoveExpired}); err != nil {
				return nil, err
			}
			if r.HolderAssigned {
				if h.unassigned, err = queueUnassign(ctx, q, p, h.number, r.IssueID, r.Holder); err != nil {
					return nil, err
				}
			}
		}
		if tell || release {
			out = append(out, h)
		}
	}
	return out, nil
}
