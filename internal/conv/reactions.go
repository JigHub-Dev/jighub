package conv

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// ReactionTarget resuelve a qué comentario cuelga una reacción: la descripción del sujeto si commentID es nil, o ese comentario,
// que debe ser del sujeto y no estar borrado. Si no, ErrNotFound.
func (s *Service) ReactionTarget(ctx context.Context, sub Subject, commentID *uuid.UUID) (uuid.UUID, error) {
	if commentID == nil {
		return s.EnsureDescriptionID(ctx, sub)
	}
	if err := s.subjectOK(sub); err != nil {
		return uuid.Nil, err
	}
	c, err := s.q.GetComment(ctx, *commentID)
	if err != nil || c.DeletedAt.Valid || c.PendingBy != nil || c.ProjectID != sub.Project.ID || c.SubjectKind != sub.Kind || c.SubjectKey != sub.Key {
		return uuid.Nil, ErrNotFound
	}
	if err := s.visibleToReact(ctx, c.ID); err != nil {
		return uuid.Nil, err
	}
	return c.ID, nil
}

// visibleToReact: a un comentario oculto por moderación no se le reacciona ni se le cuentan las reacciones; es como si no estuviera.
func (s *Service) visibleToReact(ctx context.Context, id uuid.UUID) error {
	hidden, err := s.IsHidden(ctx, id)
	if err != nil {
		return err
	}
	if hidden {
		return ErrNotFound
	}
	return nil
}

// SetReaction pone (on) o quita (!on) la reacción de una persona. A diferencia de ToggleReaction es idempotente: repetirla no
// la invierte. Devuelve si algo cambió.
func (s *Service) SetReaction(ctx context.Context, commentID, userID uuid.UUID, emoji string, on bool) (bool, error) {
	if !validEmoji(emoji) {
		return false, ErrBadEmoji
	}
	c, err := s.q.GetComment(ctx, commentID)
	if err != nil || c.DeletedAt.Valid || c.PendingBy != nil {
		return false, ErrNotFound
	}
	if err := s.visibleToReact(ctx, commentID); err != nil {
		return false, err
	}
	if on {
		if err := s.reactable(ctx, c); err != nil {
			return false, err
		}
		n, err := s.q.AddReaction(ctx, store.AddReactionParams{CommentID: commentID, UserID: userID, Emoji: emoji})
		return n > 0, err
	}
	n, err := s.q.RemoveReaction(ctx, store.RemoveReactionParams{CommentID: commentID, UserID: userID, Emoji: emoji})
	return n > 0, err
}

// reactable frena una reacción nueva si la conversación del comentario está bloqueada o lo está el objeto (Kind.Locked), salvo
// para quien modera. Vale también para la descripción, que es un comentario más.
func (s *Service) reactable(ctx context.Context, c store.ConvComment) error {
	return s.Writable(ctx, subjectOf(c))
}

// ReactionCount es cuántas personas reaccionaron con ese emoji.
type ReactionCount struct {
	Emoji string
	Count int
}

// ReactionCounts devuelve las cuentas de un comentario, en el orden de Emojis y sin los que tienen cero.
func (s *Service) ReactionCounts(ctx context.Context, commentID uuid.UUID) ([]ReactionCount, error) {
	rows, err := s.q.CountReactionsOf(ctx, commentID)
	if err != nil {
		return nil, err
	}
	by := map[string]int{}
	for _, r := range rows {
		by[r.Emoji] = int(r.N)
	}
	var out []ReactionCount
	for _, e := range Emojis {
		if n := by[e.Key]; n > 0 {
			out = append(out, ReactionCount{Emoji: e.Key, Count: n})
		}
	}
	return out, nil
}
