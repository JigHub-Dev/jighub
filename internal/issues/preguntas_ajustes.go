package issues

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Plazo y topes de las preguntas de un proyecto. Sin fila guardada rigen los de fábrica. Los cambia una persona con los
// ajustes del proyecto, solo en la web (internal/web/preguntas_ajustes.go). Un cambio vale para lo que se pregunte después:
// cada pregunta guarda su caducidad al hacerse.

// QuestionLimits son el plazo, en horas, y los topes.
type QuestionLimits struct {
	Hours       int // lo que espera una pregunta antes de caducar
	PerAgent    int // esperando a la vez, de un agente
	PerOwner    int // esperando a la vez, de los agentes de un mismo responsable
	PerProject  int // esperando a la vez
	PerDayOwner int // hechas en 24 h por los agentes de un responsable
}

// Hasta dónde se pueden subir. Por encima de questionsListed la lista no enseñaría todo lo que espera.
const (
	QuestionMaxHours    = 720
	QuestionMaxPerAgent = 50
	QuestionMaxWaiting  = questionsListed
	QuestionMaxPerDay   = 1000
)

// ErrQuestionSettings dice que una cifra se sale de su margen.
var ErrQuestionSettings = errors.New("el plazo va de 1 a 720 horas; por agente, de 1 a 50; por responsable y en el proyecto, de 1 a 150; en 24 horas, de 1 a 1000")

// DefaultQuestionLimits son los de un proyecto que no los ha cambiado.
func DefaultQuestionLimits() QuestionLimits {
	return QuestionLimits{Hours: int(QuestionTTL.Hours()), PerAgent: QuestionsPerAgent, PerOwner: QuestionsPerOwner,
		PerProject: QuestionsPerProject, PerDayOwner: QuestionsPerDayOwner}
}

func (l QuestionLimits) valid() bool {
	in := func(n, top int) bool { return n >= 1 && n <= top }
	return in(l.Hours, QuestionMaxHours) && in(l.PerAgent, QuestionMaxPerAgent) && in(l.PerOwner, QuestionMaxWaiting) &&
		in(l.PerProject, QuestionMaxWaiting) && in(l.PerDayOwner, QuestionMaxPerDay)
}

// QuestionLimits son los que rigen en el proyecto.
func (s *Service) QuestionLimits(ctx context.Context, p conv.Project) (QuestionLimits, error) {
	return questionLimits(ctx, s.q, p.ID)
}

func questionLimits(ctx context.Context, q store.Querier, project uuid.UUID) (QuestionLimits, error) {
	r, err := q.QuestionSettingsGet(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultQuestionLimits(), nil
	}
	if err != nil {
		return QuestionLimits{}, err
	}
	return QuestionLimits{Hours: int(r.TtlHours), PerAgent: int(r.PerAgent), PerOwner: int(r.PerOwner),
		PerProject: int(r.PerProject), PerDayOwner: int(r.PerDayOwner)}, nil
}

// SetQuestionLimits guarda los del proyecto. Quién puede lo decide quien llama.
func (s *Service) SetQuestionLimits(ctx context.Context, p conv.Project, in QuestionLimits) error {
	if !in.valid() {
		return ErrQuestionSettings
	}
	return s.q.QuestionSettingsPut(ctx, store.QuestionSettingsPutParams{ProjectID: p.ID, TtlHours: int32(in.Hours),
		PerAgent: int32(in.PerAgent), PerOwner: int32(in.PerOwner), PerProject: int32(in.PerProject), PerDayOwner: int32(in.PerDayOwner)})
}
