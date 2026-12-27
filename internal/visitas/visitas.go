// Package visitas recuerda cuándo vio cada quien una conversación y dice qué hay de nuevo desde entonces.
package visitas

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/store"
)

// Comment es un comentario que quien pregunta todavía no vio.
type Comment struct {
	ID        uuid.UUID
	Author    string
	Agent     bool
	Body      string
	CreatedAt time.Time
}

// Unseen es lo nuevo desde Since. Comments trae los primeros; Total los cuenta todos.
type Unseen struct {
	Since    time.Time // cero: nunca se visitó
	Total    int
	Comments []Comment
}

// Service lee y apunta las visitas.
type Service struct{ q store.Querier }

// New arma el servicio.
func New(q store.Querier) *Service { return &Service{q: q} }

func (s *Service) list(ctx context.Context, sub conv.Subject, user uuid.UUID, since pgtype.Timestamptz, limit int) (Unseen, error) {
	out := Unseen{Since: since.Time}
	rows, err := s.q.ListUnseenComments(ctx, store.ListUnseenCommentsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
		Since: since, Viewer: user, N: int32(limit)})
	if err != nil {
		return Unseen{}, err
	}
	for _, r := range rows {
		out.Total = int(r.Total)
		out.Comments = append(out.Comments, Comment{ID: r.ID, Author: r.AuthorName, Agent: r.AuthorKind == "agent", Body: r.Body, CreatedAt: r.CreatedAt.Time})
	}
	return out, nil
}

// toca apunta la visita y devuelve desde cuándo es nuevo. En una precarga no apunta nada (db.Despues).
func (s *Service) toca(ctx context.Context, v store.TouchConvVisitParams) (pgtype.Timestamptz, error) {
	if db.Despues(ctx) {
		return s.q.NextConvVisit(ctx, store.NextConvVisitParams(v))
	}
	return s.q.TouchConvVisit(ctx, v)
}

// Visit apunta que user está viendo la conversación y devuelve lo nuevo de esta visita.
func (s *Service) Visit(ctx context.Context, sub conv.Subject, user uuid.UUID) (Unseen, error) {
	since, err := s.toca(ctx, store.TouchConvVisitParams{UserID: user, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return Unseen{}, err
	}
	return s.list(ctx, sub, user, since, 1)
}

// Peek es lo nuevo desde la última visita, sin moverla. Sin visita previa no hay nada que señalar: Since queda en cero.
func (s *Service) Peek(ctx context.Context, sub conv.Subject, user uuid.UUID, limit int) (Unseen, error) {
	seen, err := s.q.GetConvVisit(ctx, store.GetConvVisitParams{UserID: user, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return Unseen{}, nil
	} else if err != nil {
		return Unseen{}, err
	}
	return s.list(ctx, sub, user, seen, limit)
}

// Mark da por visto todo lo que hay.
func (s *Service) Mark(ctx context.Context, sub conv.Subject, user uuid.UUID) error {
	return s.q.MarkConvVisit(ctx, store.MarkConvVisitParams{UserID: user, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
}

// MarkAll da por visto todo lo que hay en las conversaciones de un tipo ya visitadas en el proyecto. Las que nunca se
// abrieron no señalan nada nuevo, así que no hace falta apuntarlas.
func (s *Service) MarkAll(ctx context.Context, project, user uuid.UUID, kind string) error {
	return s.q.MarkConvVisitsOfKind(ctx, store.MarkConvVisitsOfKindParams{UserID: user, ProjectID: project, SubjectKind: kind})
}
