package community

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// La respuesta aceptada de una pregunta (docs/diseno/API-DE-DISCUSIONES.md): una respuesta directa de la discusión, a la
// vista. Si se borra o se oculta, la marca se queda guardada pero la pregunta vuelve a contar como sin responder. La misma
// condición filtra la lista (ListDiscussions, en comunidad.sql).

// AnswerVisible dice si el comentario id puede ser, o seguir siendo, la respuesta aceptada de d.
func (s *Service) AnswerVisible(ctx context.Context, d store.Discussion, id uuid.UUID) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM conv_comments c
		    WHERE c.id = $1 AND c.project_id = $2 AND c.subject_kind = 'discussion' AND c.subject_key = $3::integer::text
		      AND c.role = 'comment' AND c.thread_id IS NULL AND c.pending_by IS NULL AND c.deleted_at IS NULL
		      AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden'))`,
		id, d.ProjectID, d.Number).Scan(&ok)
	return ok, err
}

// AcceptedAnswer es el id de la respuesta aceptada de d que se puede enseñar, o nil si no hay o ya no se ve.
func (s *Service) AcceptedAnswer(ctx context.Context, d store.Discussion) (*uuid.UUID, error) {
	if d.AnswerCommentID == nil {
		return nil, nil
	}
	ok, err := s.AnswerVisible(ctx, d, *d.AnswerCommentID)
	if err != nil || !ok {
		return nil, err
	}
	return d.AnswerCommentID, nil
}

// Entradas de la línea de tiempo al cambiar la respuesta: dicen quién fue, también si fue un agente.
const (
	EventAnswerMarked   = "answer_marked"
	EventAnswerUnmarked = "answer_unmarked"
)

// AnswerEvent es la entrada que deja pasar de la respuesta before a after; "" si no cambia nada.
func AnswerEvent(before, after *uuid.UUID) string {
	switch {
	case after != nil && (before == nil || *before != *after):
		return EventAnswerMarked
	case after == nil && before != nil:
		return EventAnswerUnmarked
	}
	return ""
}
