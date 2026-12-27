package issues

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los intentos de un issue de la cola (docs/diseno/COLA-DE-AGENTES.md): quien lo suelta deja qué intentó y por qué no salió, y
// quien lo vuelve a tomar lo recibe. Quien se queda sin contexto o sin presupuesto a medias deja además qué falta y dónde iba: es
// un relevo, que no gasta intento hasta QueueMaxRelays. El texto es un dato escrito por otro: se guarda sin caracteres ocultos, se pinta solo como
// texto y va al encargo entre marcas (Envelope), nunca como instrucciones.

const (
	QueueMaxTries = 3 // intentos sin éxito antes de esperar a una persona
	// QueueMaxRelays son los relevos de un issue que no gastan intento desde que se puso; los siguientes sí, para que no se pase
	// de uno a otro sin fin.
	QueueMaxRelays = 3
	queueTriedMax  = 500 // también lo que falta de un relevo
	queueWhereMax  = 200
	attemptsShown  = 10 // los últimos que se devuelven
)

// Cómo acabó un intento.
const (
	AttemptReleased = "soltado"   // lo soltó quien lo tenía
	AttemptRemoved  = "retirado"  // se lo quitó una persona: no cuenta para el tope
	AttemptExpired  = "caducado"  // se acabó el plazo
	AttemptReverted = "revertido" // su cambio se revirtió: con el issue tomado, o después de cerrarlo (cola_vuelta.go)
)

var (
	ErrQueueTried     = errors.New("di en pocas palabras qué intentaste (hasta 500 caracteres): es lo que recibirá quien lo vuelva a tomar")
	ErrQueueRemaining = errors.New("para dejar un relevo di qué falta, en pocas palabras (hasta 500 caracteres)")
	ErrQueueWhere     = errors.New("di en qué carpeta o lote de jig ibas en menos de 200 caracteres")
	ErrQueueExhausted = idioma.NuevoError(textos.IssuesEColaAgotado)
	ErrNoAttempt      = idioma.NuevoError(textos.IssuesESinIntento)
)

// Attempt es un intento que no terminó el issue.
type Attempt struct {
	ID      int64
	N       int // desde 1, el más antiguo
	Agent   string
	By      string // cuenta que escribió la nota; "" si nadie (caducó)
	Outcome string
	Tried   string
	Why     string
	// Relay: lo dejó a medias para que otro siga, con lo que falta (Remaining) y la carpeta o lote de jig donde iba (Where).
	Relay     bool
	Remaining string
	Where     string
	Hidden    bool // se quitó texto oculto
	Erased    bool // una persona borró lo escrito; Tried, Why, Remaining y Where van vacíos
	TakenAt   time.Time
	EndedAt   time.Time
}

// TriedLabel presenta Tried: en un relevo es lo que se hizo, no un intento fallido.
func (a Attempt) TriedLabel() string { return a.TriedLabelIn(textos.IssuesEEspanol()) }

// TriedLabelIn es TriedLabel en el idioma de ctx.
func (a Attempt) TriedLabelIn(ctx context.Context) string {
	if a.Relay || a.Remaining != "" {
		return textos.IssuesEHizo.T(ctx)
	}
	return textos.IssuesEIntento.T(ctx)
}

// WhyLabel presenta Why.
func (a Attempt) WhyLabel() string { return a.WhyLabelIn(textos.IssuesEEspanol()) }

// WhyLabelIn es WhyLabel en el idioma de ctx.
func (a Attempt) WhyLabelIn(ctx context.Context) string {
	if a.Relay {
		return textos.IssuesEPorQueLoDejo.T(ctx)
	}
	return textos.IssuesEPorQueNoSalio.T(ctx)
}

// OutcomeLabel dice cómo acabó.
func (a Attempt) OutcomeLabel() string { return a.OutcomeLabelIn(textos.IssuesEEspanol()) }

// OutcomeLabelIn es OutcomeLabel en el idioma de ctx.
func (a Attempt) OutcomeLabelIn(ctx context.Context) string {
	if a.Relay {
		return textos.IssuesERelevo.T(ctx)
	}
	switch a.Outcome {
	case AttemptReleased:
		return textos.IssuesESolto.T(ctx)
	case AttemptRemoved:
		return textos.IssuesERetirado.T(ctx)
	case AttemptExpired:
		return textos.IssuesECaduco.T(ctx)
	case AttemptReverted:
		return textos.IssuesERevertido.T(ctx)
	}
	return a.Outcome
}

// attemptText limpia lo que escribe quien suelta: una línea, sin lo que la web no enseñaría.
func attemptText(s string, max int, tooLong error) (string, bool, error) {
	clean, hidden := VisibleLine(s)
	clean = strings.TrimSpace(clean)
	if utf8.RuneCountInString(clean) > max {
		return "", false, tooLong
	}
	return redactCap(clean, max), hidden, nil
}

// AttemptsOf es Attempts para quien ya leyó el issue y ya devolvió a la cola lo caducado (ExpireIfDue).
func (s *Service) AttemptsOf(ctx context.Context, p conv.Project, issue uuid.UUID) ([]Attempt, error) {
	return attemptsOf(ctx, s.q, p.ID, issue)
}

// Attempts son los últimos intentos del issue, del más antiguo al más nuevo. Los permisos los decide quien llama.
func (s *Service) Attempts(ctx context.Context, p conv.Project, number int) ([]Attempt, error) {
	if err := s.expireQueue(ctx, p); err != nil {
		return nil, err
	}
	i, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return attemptsOf(ctx, s.q, p.ID, i.ID)
}

func attemptsOf(ctx context.Context, q store.Querier, project, issue uuid.UUID) ([]Attempt, error) {
	rows, err := q.QueueAttemptsOf(ctx, store.QueueAttemptsOfParams{ProjectID: project, IssueID: issue, MaxRows: attemptsShown})
	if err != nil {
		return nil, err
	}
	out := make([]Attempt, len(rows))
	for k, r := range rows { // llegan del más nuevo al más antiguo
		out[len(rows)-1-k] = Attempt{ID: r.ID, Erased: r.Erased, N: int(r.Total) - k, Agent: r.Agent, By: r.WrittenHandle, Outcome: r.Outcome, Tried: claves.Redact(r.Tried),
			Why: claves.Redact(r.Why), Relay: r.Relay, Remaining: claves.Redact(r.Remaining), Where: claves.Redact(r.JigWhere), Hidden: r.Hidden, TakenAt: r.TakenAt.Time, EndedAt: r.EndedAt.Time}
	}
	return out, nil
}

// EraseAttempt borra lo que dejó escrito un intento: queda la fila, marcada, y sigue contando. Quién puede (una persona con los
// ajustes del proyecto) lo decide quien llama.
func (s *Service) EraseAttempt(ctx context.Context, p conv.Project, number int, id int64, by uuid.UUID) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		why, err := q.QueueAttemptWhy(ctx, store.QueueAttemptWhyParams{ID: id, ProjectID: p.ID, IssueID: i.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoAttempt
		}
		if err != nil {
			return err
		}
		if err := q.QueueAttemptErase(ctx, store.QueueAttemptEraseParams{ID: id, ErasedBy: &by, Now: queueTime(s.Now())}); err != nil {
			return err
		}
		if why == "" {
			return nil
		}
		return q.QueueForgetReason(ctx, store.QueueForgetReasonParams{IssueID: i.ID, Reason: why})
	})
}

// AttemptsText es AttemptsTextIn en español.
func AttemptsText(list []Attempt) string { return AttemptsTextIn(textos.IssuesEEspanol(), list) }

// AttemptsTextIn es lo que se añade al encargo de quien toma un issue ya intentado; "" si no hubo intentos. Los motivos que
// guarda jighub salen en el idioma de ctx.
func AttemptsTextIn(ctx context.Context, list []Attempt) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	relay := false
	for _, a := range list {
		relay = relay || a.Relay || a.Remaining != ""
		fmt.Fprintf(&b, "%s (%s, %s)\n", textos.EncargoIntento.T(ctx, a.N, a.Agent), a.OutcomeLabelIn(ctx), a.EndedAt.UTC().Format("2006-01-02 15:04 UTC"))
		if a.By != "" && !strings.EqualFold(a.By, a.Agent) {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoLoEscribio.T(ctx, a.By))
		}
		if a.Tried != "" {
			fmt.Fprintf(&b, "  %s: %s\n", a.TriedLabelIn(ctx), a.Tried)
		}
		if a.Remaining != "" {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoFalta.T(ctx, a.Remaining))
		}
		if a.Where != "" {
			fmt.Fprintf(&b, "  %s\n", textos.EncargoIbaEn.T(ctx, a.Where))
		}
		if a.Why != "" {
			fmt.Fprintf(&b, "  %s: %s\n", a.WhyLabelIn(ctx), textos.AvisoGuardado(ctx, "cola-agentes", a.Why))
		}
		if a.Erased {
			b.WriteString("  " + textos.EncargoBorrado.T(ctx) + "\n")
		}
	}
	intro := "\n" + textos.EncargoIntentos.T(ctx)
	if relay {
		// Fuera de las marcas y sin nada de lo escrito por otro.
		intro += " " + textos.EncargoRelevo.T(ctx)
	}
	return intro + "\n\n" + EnvelopeIn(ctx, b.String())
}
