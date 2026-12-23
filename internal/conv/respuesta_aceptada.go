package conv

// Aviso a quien escribió la respuesta que se acaba de marcar como aceptada en una pregunta. Va a «Para mirar», al correo (con
// las respuestas) y al teléfono no. Es un aviso por respuesta: quitar la marca y volver a ponerla no avisa otra vez.

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/md"
	"jighub/internal/store"
)

// NoticeAnswerAccepted es el tipo de ese aviso.
const NoticeAnswerAccepted = "answer_accepted"

// NotifyAnswerAccepted avisa al autor del comentario id, marcado por actor como respuesta de la discusión sub. No llega a quien
// marca la suya, a quien ya no lee el proyecto, a quien silenció la discusión o a ese agente, ni con un bloqueo de por medio.
func (s *Service) NotifyAnswerAccepted(ctx context.Context, sub Subject, actor Actor, id uuid.UUID) error {
	c, err := s.q.GetComment(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.ProjectID != sub.Project.ID || c.SubjectKind != sub.Kind || c.SubjectKey != sub.Key {
		return nil
	}
	n := store.InsertNoticeParams{ProjectID: sub.Project.ID, Kind: NoticeAnswerAccepted, SubjectKind: sub.Kind, SubjectKey: sub.Key,
		CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(c.Body, 160)}
	switch {
	case c.AuthorID != nil:
		to := *c.AuthorID
		if actor.UserID != nil && *actor.UserID == to || !s.reads(ctx, to, sub.Project.ID) {
			return nil
		}
		muters, err := s.Muters(ctx, sub)
		if err != nil || slices.Contains(muters, to) {
			return err
		}
		if actor.Kind == "agent" {
			muted, err := s.q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: to, Agent: actor.Name})
			if err != nil || muted {
				return err
			}
		}
		n.RecipientUserID = &to
	case c.AuthorKind == "agent" && c.AuthorName != actor.Name:
		n.RecipientAgent = &c.AuthorName
	default:
		return nil // importada, o de una cuenta que ya no está
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		_, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: n})
		return err
	})
}
