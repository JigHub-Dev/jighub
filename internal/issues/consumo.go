package issues

// Cuánto llevan los agentes de una cuenta de los topes de preguntas de un proyecto («jh topes»): el mismo recuento y los mismos
// topes que Ask.

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// QuestionUsage son las preguntas que cuentan contra owner (la persona u organización responsable) en el proyecto. agent, si no
// va vacío, añade el tope de ese agente. No dice nada de las preguntas de otras cuentas: el tope del proyecto entero no sale.
func (s *Service) QuestionUsage(ctx context.Context, p conv.Project, owner uuid.UUID, agent string) ([]tope.Consumo, error) {
	if err := s.expireQuestions(ctx, p); err != nil {
		return nil, err
	}
	limits, err := s.QuestionLimits(ctx, p)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	since := queueTime(now.Add(-24 * time.Hour))
	n, err := s.q.QuestionCounts(ctx, store.QuestionCountsParams{ProjectID: p.ID, Agent: agent, Owner: owner, Since: since})
	if err != nil {
		return nil, err
	}
	const free = "Se libera al contestarse, retirarse o caducar alguna."
	var out []tope.Consumo
	if agent != "" {
		out = append(out, tope.Counted("questions_agent_waiting", "Preguntas de este agente esperando respuesta", int64(limits.PerAgent), n.ByAgent, free))
	}
	out = append(out, tope.Counted("questions_waiting", "Preguntas de tus agentes esperando respuesta", int64(limits.PerOwner), n.ByOwner, free))
	day := tope.Consumo{Key: "questions_day", Label: "Preguntas de tus agentes en 24 horas", Limit: int64(limits.PerDayOwner), Used: n.Recent,
		Window: 24 * time.Hour}
	if n.Recent > 0 {
		oldest, err := s.q.OldestQuestionSince(ctx, store.OldestQuestionSinceParams{ProjectID: p.ID, Owner: owner, Since: since})
		if err != nil {
			return nil, err
		}
		day.FreesAt = oldest.Time.Add(24 * time.Hour)
	}
	return append(out, day), nil
}
