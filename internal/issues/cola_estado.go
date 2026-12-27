package issues

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El estado de trabajo de un issue tomado (docs/diseno/COLA-DE-AGENTES.md): soltar exige que el agente llegue vivo hasta ahí.
// Lo que guarda mientras trabaja no se pierde si se le corta la sesión: al caducar el plazo (o si una persona se lo quita o lo
// saca de la cola) pasa al intento y va en el encargo de quien lo tome, como lo de un relevo. Es texto suyo: se limpia igual y se
// trata como dato.

// WorkState es qué hizo, qué falta y dónde va (carpeta o lote de jig).
type WorkState struct {
	Done      string
	Remaining string
	Where     string
	Hidden    bool // se quitó texto oculto
	At        time.Time
	// Tokens: los que dice el agente que lleva gastados en esta toma, en total; solo para el tope de la tarea (cola_tope.go).
	Tokens int64
}

// Empty dice si no hay nada apuntado.
func (w WorkState) Empty() bool { return w.Done == "" && w.Remaining == "" && w.Where == "" }

// ErrQueueState es un estado que no cabe.
var ErrQueueState = errors.New("el estado va en pocas palabras: qué hiciste y qué falta (hasta 500 caracteres cada uno) y dónde ibas (hasta 200)")

func (w WorkState) clean() (WorkState, error) {
	var out WorkState
	var a, b, c bool
	var err error
	if out.Done, a, err = attemptText(w.Done, queueTriedMax, ErrQueueState); err != nil {
		return out, err
	}
	if out.Remaining, b, err = attemptText(w.Remaining, queueTriedMax, ErrQueueState); err != nil {
		return out, err
	}
	if out.Where, c, err = attemptText(w.Where, queueWhereMax, ErrQueueState); err != nil {
		return out, err
	}
	out.Hidden = a || b || c
	if w.Tokens < 0 || w.Tokens > QueueCapMaxTokens {
		return out, ErrQueueCap
	}
	out.Tokens = w.Tokens
	return out, nil
}

// SaveTaken renueva el plazo como RenewTaken y guarda el estado de trabajo, que sustituye al anterior. Vacío, solo renueva.
func (s *Service) SaveTaken(ctx context.Context, p conv.Project, number int, t Taker, state WorkState) (time.Time, error) {
	state, err := state.clean()
	if err != nil {
		return time.Time{}, err
	}
	return s.renewTaken(ctx, p, number, t, func(ctx context.Context, q *store.Queries, issue store.Issue) error {
		if state.Tokens > 0 {
			if err := q.QueueCapSpend(ctx, store.QueueCapSpendParams{Tokens: state.Tokens, IssueID: issue.ID}); err != nil {
				return err
			}
		}
		if state.Empty() {
			return nil
		}
		return q.QueueSave(ctx, store.QueueSaveParams{IssueID: issue.ID, Done: state.Done, Remaining: state.Remaining, JigWhere: state.Where,
			Hidden: state.Hidden, Now: queueTime(s.Now())})
	})
}

// TakenNews es lo que cambió en un issue desde que se tomó. Quien lo tiene lo lee antes de seguir.
type TakenNews struct {
	Comments    int  // comentarios de otros; los del nombre que lo tiene no cuentan
	TextChanged bool // reescribieron el título o la descripción
	Blocked     bool // ahora lo bloquea otro issue abierto
}

// NewsSinceTaken dice qué cambió en el issue tomado.
func (s *Service) NewsSinceTaken(ctx context.Context, p conv.Project, number int) (TakenNews, error) {
	r, err := s.q.QueueNewsSinceTaken(ctx, store.QueueNewsSinceTakenParams{ProjectID: p.ID, Number: int32(number)})
	return TakenNews{Comments: int(r.Comments), TextChanged: r.TextChanged, Blocked: r.Blocked}, err
}

// TakenAgain vuelve a juntar lo que se entregó al tomar el issue, para que quien lo tiene y perdió el contexto pida otra vez el
// encargo. No toma ni asigna nada. Quien llama ya comprobó que es suyo (SaveTaken) y que su texto sigue siendo el aprobado.
func (s *Service) TakenAgain(ctx context.Context, p conv.Project, number int) (*Taken, error) {
	items, err := s.Queue(ctx, p)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(items, func(i QueueItem) bool { return i.Number == number })
	if at < 0 {
		return nil, ErrNotQueued
	}
	it := items[at]
	issue, err := s.Get(ctx, p, number)
	if err != nil {
		return nil, err
	}
	d, err := s.q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: p.ID, SubjectKind: "issue", SubjectKey: Subject(p, number).Key})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	out := &Taken{Issue: issue, Body: d.Body, Until: it.ExpiresAt, Needs: it.Needs, Folders: it.Folders, Size: it.Size, Level: it.Level, Clashes: it.Clashes, Cap: it.Cap}
	if out.Attempts, err = attemptsOf(ctx, s.q, p.ID, issue.ID); err != nil {
		return nil, err
	}
	if out.Reverted, out.RevertedTotal, err = revertedFixesOf(ctx, s.q, p.ID, number); err != nil {
		return nil, err
	}
	// Sin el nombre del tipo el encargo sigue sirviendo.
	_ = s.fillTypes(ctx, []conv.Project{p}, []*Issue{&out.Issue})
	return out, nil
}

// keepState pasa a un intento, que no gasta ninguno, lo guardado por quien pierde el issue sin soltarlo ni caducar. Quitar la
// asignación a mano lo hace el disparador jighub_cola_asignado.
func (s *Service) keepState(ctx context.Context, q *store.Queries, p conv.Project, issue uuid.UUID, e store.QueueEntryRow, why string) error {
	if e.Holder == "" || (WorkState{Done: e.ProgressDone, Remaining: e.ProgressRemaining, Where: e.ProgressWhere}).Empty() {
		return nil
	}
	return q.QueueAttemptAdd(ctx, store.QueueAttemptAddParams{ProjectID: p.ID, IssueID: issue, Agent: e.Holder, WrittenBy: e.HolderUser,
		Outcome: AttemptRemoved, Tried: e.ProgressDone, Why: why, Remaining: e.ProgressRemaining, JigWhere: e.ProgressWhere,
		Hidden: e.ProgressHidden, TakenAt: e.TakenAt, EndedAt: queueTime(s.Now())})
}

// SavedText es el estado guardado tal como se le devuelve a quien lo tiene, entre marcas; "" si no hay.
func SavedText(done, remaining, where string) string {
	return SavedTextIn(textos.IssuesEEspanol(), done, remaining, where)
}

// SavedTextIn es SavedText en el idioma de ctx.
func SavedTextIn(ctx context.Context, done, remaining, where string) string {
	var b strings.Builder
	for _, l := range [][2]string{{textos.EncargoHiciste.T(ctx), done}, {textos.EncargoFaltaRotulo.T(ctx), remaining}, {textos.EncargoIbas.T(ctx), where}} {
		if l[1] != "" {
			b.WriteString(l[0] + ": " + claves.Redact(l[1]) + "\n") // lo guardado antes de tapar al escribir se tapa aquí
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return textos.EncargoEstado.T(ctx) + "\n\n" + EnvelopeIn(ctx, b.String())
}
