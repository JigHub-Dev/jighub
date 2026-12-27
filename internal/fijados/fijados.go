// Package fijados guarda el comentario fijado arriba de una conversación. Quién puede fijar (project.land) lo comprueba quien llama.
package fijados

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

var (
	ErrComment  = errors.New("ese comentario no se puede fijar: no es de esta conversación o está borrado u oculto") // idioma: no
	ErrNotFound = errors.New("no hay ningún comentario fijado")                                                      // idioma: no
)

// Pin es el comentario fijado.
type Pin struct {
	CommentID uuid.UUID
	Author    string
	Agent     bool
	Body      string // Markdown
	CreatedAt time.Time
	PinnedBy  string
	PinnedAt  time.Time
}

// Service lee y cambia el fijado.
type Service struct{ q store.Querier }

// New arma el servicio.
func New(q store.Querier) *Service { return &Service{q: q} }

// Get devuelve el comentario fijado, o nil si no hay uno que enseñar.
func (s *Service) Get(ctx context.Context, sub conv.Subject) (*Pin, error) {
	r, err := s.q.GetConvPin(ctx, store.GetConvPinParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	p := &Pin{CommentID: r.CommentID, Author: r.AuthorName, Agent: r.AuthorKind == "agent", Body: r.Body, CreatedAt: r.CreatedAt.Time, PinnedAt: r.PinnedAt.Time}
	if r.PinnedBy != nil {
		p.PinnedBy = *r.PinnedBy
	}
	return p, nil
}

// Set fija un comentario, en lugar del que hubiera.
func (s *Service) Set(ctx context.Context, sub conv.Subject, comment, by uuid.UUID) error {
	n, err := s.q.SetConvPin(ctx, store.SetConvPinParams{PinnedBy: by, CommentID: comment, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrComment
	}
	return nil
}

// Remove quita el fijado.
func (s *Service) Remove(ctx context.Context, sub conv.Subject) error {
	n, err := s.q.DeleteConvPin(ctx, store.DeleteConvPinParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
