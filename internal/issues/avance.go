package issues

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// En qué va un agente (docs/diseno/AVANCE-DE-AGENTES.md): una línea corta que dice de sí mismo («probando», «voy 3 de 5») y si
// está atascado. Es su palabra: se enseña como dato ajeno y solo a miembros, caduca sola y no vale como prueba de vida (no
// renueva tomas ni cambia quién cuenta como parado).

const (
	ProgressMaxText = 100
	// ProgressTTL es lo que dura una línea; ProgressStuckTTL, la de quien dice estar atascado, que puede pasar rato sin llamar.
	ProgressTTL      = 30 * time.Minute
	ProgressStuckTTL = 2 * time.Hour
	// ProgressGap es lo que tiene que pasar entre dos cambios de un agente. Declararse atascado no espera.
	ProgressGap    = 30 * time.Second
	ProgressNames  = 50 // nombres a la vez por cuenta y proyecto
	progressListed = 200
)

var (
	ErrProgressText  = errors.New("di en qué vas en una línea de hasta 100 caracteres")
	ErrProgressLimit = fmt.Errorf("esta cuenta ya lleva %d nombres diciendo en qué van en el proyecto: espera a que caduque alguno", ProgressNames)
)

// ProgressSoon es un cambio que llega antes de tiempo.
type ProgressSoon struct{ Wait time.Duration }

func (e *ProgressSoon) Error() string {
	return fmt.Sprintf("la línea se cambia como mucho una vez cada %d s: espera %d s", int(ProgressGap/time.Second),
		int((e.Wait+time.Second-1)/time.Second))
}

// AgentLine es lo último que dijo un agente.
type AgentLine struct {
	Account     uuid.UUID
	AccountName string
	Agent       string
	Line        string
	Stuck       bool
	Hidden      bool // se quitó texto oculto
	At          time.Time
	ExpiresAt   time.Time
	StuckSince  time.Time
}

// Says es la línea como se enseña: entre comillas, para que no se confunda con lo que dice jighub.
func (p AgentLine) Says() string {
	if p.Line == "" {
		return "No dijo en qué."
	}
	return "Dice: «" + p.Line + "»"
}

// bareSubagent es ErrQueueAgent diciendo cómo se nombra un subagente.
type bareSubagent struct{ own, asked string }

func (e bareSubagent) Error() string {
	return "«" + e.asked + "» no es tu nombre: un subagente tuyo lleva el tuyo delante, «" + e.own + "/" + e.asked + "»"
}

func (bareSubagent) Unwrap() error { return ErrQueueAgent }

// ProgressWriter decide con qué nombre habla quien llama: las reglas de la cola (QueueTaker) y, además, el subagente de un
// nombre suyo («sesión/subagente»), que es como lo llama jig.
func (s *Service) ProgressWriter(ctx context.Context, actor conv.Actor, owner uuid.UUID, asked string) (Taker, error) {
	root, sub, nested := strings.Cut(strings.TrimPrefix(strings.TrimSpace(asked), "@"), "/")
	t, err := s.QueueTaker(ctx, actor, owner, root)
	// A un agente solo se le niega un nombre que no es el suyo: lo corriente es que sea el de un subagente sin el suyo delante.
	if errors.Is(err, ErrQueueAgent) && !nested && actor.Kind == "agent" && agentName.MatchString(root) {
		return t, bareSubagent{actor.Name, root}
	}
	if err != nil || !nested {
		return t, err
	}
	name := t.Agent + "/" + sub
	if sub == "" || !agentName.MatchString(name) {
		return t, ErrQueueAgent
	}
	t.Agent = name
	return t, nil
}

// SayProgress guarda la línea de t en el proyecto, que sustituye a la anterior. Vacía y sin atasco, la retira. Repetir lo mismo
// enseguida no hace nada; cambiarlo antes de ProgressGap da ProgressSoon.
func (s *Service) SayProgress(ctx context.Context, p conv.Project, t Taker, line string, stuck bool) (AgentLine, error) {
	clean, hidden, ok := swarmLine(line, ProgressMaxText)
	if !ok {
		return AgentLine{}, ErrProgressText
	}
	clean = strings.TrimSpace(clean)
	if t.Actor.UserID == nil || t.Agent == "" {
		return AgentLine{}, ErrQueueAgent
	}
	account := *t.Actor.UserID
	began := false // empieza un atasco: se avisa fuera, una vez
	out := AgentLine{Account: account, Agent: t.Agent, Line: clean, Stuck: stuck, Hidden: hidden}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "avance:"+p.ID.String()); err != nil {
			return err
		}
		now := s.Now()
		if err := q.ProgressPurge(ctx, store.ProgressPurgeParams{ProjectID: p.ID, Now: queueTime(now), Before: queueTime(now.Add(-ProgressGap))}); err != nil {
			return err
		}
		old, err := q.ProgressGet(ctx, store.ProgressGetParams{ProjectID: p.ID, Account: account, Agent: t.Agent})
		found := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		live := found && old.ExpiresAt.Time.After(now)
		empty := clean == "" && !stuck
		if empty && !live {
			return nil
		}
		if wait := old.SaidAt.Time.Add(ProgressGap).Sub(now); found && wait > 0 {
			switch {
			case live && old.Line == clean && old.Stuck == stuck:
				out.At, out.ExpiresAt, out.StuckSince = old.SaidAt.Time, old.ExpiresAt.Time, old.StuckSince.Time
				return nil
			case stuck && !(live && old.Stuck):
			default:
				return &ProgressSoon{Wait: wait}
			}
		}
		out.At, out.ExpiresAt = now, now.Add(ProgressTTL)
		switch {
		case empty:
			out.ExpiresAt = now
		case stuck:
			out.ExpiresAt, out.StuckSince = now.Add(ProgressStuckTTL), now
			if live && old.Stuck && old.StuckSince.Valid {
				out.StuckSince = old.StuckSince.Time // el mismo atasco: no vuelve a contar
			} else {
				began = true
			}
		}
		since := queueTime(out.StuckSince)
		since.Valid = !out.StuckSince.IsZero()
		if found {
			return q.ProgressUpdate(ctx, store.ProgressUpdateParams{ProjectID: p.ID, Account: account, Agent: t.Agent, Line: clean, Stuck: stuck,
				Hidden: hidden, SaidAt: queueTime(now), ExpiresAt: queueTime(out.ExpiresAt), StuckSince: since})
		}
		n, err := q.ProgressCount(ctx, store.ProgressCountParams{ProjectID: p.ID, Account: account})
		if err != nil {
			return err
		}
		if n >= ProgressNames {
			return ErrProgressLimit
		}
		return q.ProgressInsert(ctx, store.ProgressInsertParams{ProjectID: p.ID, Account: account, Agent: t.Agent, Line: clean, Stuck: stuck,
			Hidden: hidden, SaidAt: queueTime(now), ExpiresAt: queueTime(out.ExpiresAt), StuckSince: since})
	})
	if err != nil {
		return AgentLine{}, err
	}
	if began {
		s.stuckBegan(ctx, p, account, t.Agent, out.StuckSince)
	}
	return out, nil
}

// unstick retira el «estoy atascado» de quien entró el @tx que cierra un issue, si lo dijo antes de entrarlo: ya no espera a
// nadie, y sin esto la persona lo seguía viendo parado hasta que caducaba. Si algo no se puede leer, caduca como siempre.
func (s *Service) unstick(ctx context.Context, p conv.Project, tx int64) {
	rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: tx})
	if err != nil || rec.Agent == "" || !rec.LandedAt.Valid {
		return
	}
	by, err := autoria.DeCambio(ctx, s.q, p.ID, uint64(tx))
	if err != nil {
		return
	}
	for _, account := range []*uuid.UUID{by.Autor, by.Unio} {
		if account == nil {
			continue
		}
		old, err := s.q.ProgressGet(ctx, store.ProgressGetParams{ProjectID: p.ID, Account: *account, Agent: rec.Agent})
		if err != nil || !old.Stuck || old.StuckSince.Time.After(rec.LandedAt.Time) {
			continue
		}
		if err := s.q.ProgressUpdate(ctx, store.ProgressUpdateParams{ProjectID: p.ID, Account: *account, Agent: rec.Agent,
			SaidAt: old.SaidAt, ExpiresAt: queueTime(s.Now())}); err != nil {
			slog.WarnContext(ctx, "avance: no se pudo retirar el atasco", "proyecto", p.Slug, "tx", tx, "error", err)
		}
		return
	}
}

// LiveProgress es lo vigente del proyecto, lo atascado primero. Es de los miembros: lo comprueba quien llama.
func (s *Service) LiveProgress(ctx context.Context, project uuid.UUID) ([]AgentLine, error) {
	rows, err := s.q.ProgressLive(ctx, store.ProgressLiveParams{ProjectID: project, Now: queueTime(s.Now()), MaxRows: progressListed})
	if err != nil {
		return nil, err
	}
	out := make([]AgentLine, len(rows))
	for k, r := range rows {
		out[k] = AgentLine{Account: r.Account, AccountName: r.AccountHandle, Agent: r.Agent, Line: claves.Redact(r.Line), Stuck: r.Stuck, Hidden: r.Hidden,
			At: r.SaidAt.Time, ExpiresAt: r.ExpiresAt.Time, StuckSince: r.StuckSince.Time}
	}
	return out, nil
}
