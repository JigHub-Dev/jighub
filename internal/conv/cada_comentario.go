package conv

// «Avisarme de cada comentario»: quien sigue un sujeto cuyo tipo lo ofrece (`Kind.EveryComment`, hoy los issues) puede pedir
// además los comentarios nuevos. Es una marca sobre su suscripción (`conv_subscriptions.every_comment`): silenciar o dejar de
// seguir la quita de en medio, y suscribirse sin más la apaga. El aviso es el mismo de seguir una discusión
// (discusiones_seguir.go): bandeja y /avisos, sin correo ni teléfono.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/db"
)

func (s *Service) offersEveryComment(sub Subject) bool {
	k, ok := s.KindOf(sub.Kind)
	return ok && k.Subscribable && k.EveryComment
}

// SetEveryComment suscribe a la persona y le avisa además de cada comentario nuevo.
func (s *Service) SetEveryComment(ctx context.Context, sub Subject, userID uuid.UUID) error {
	if !s.offersEveryComment(sub) {
		return ErrBadSubscription
	}
	if err := s.SetSubscription(ctx, sub, userID, SubSubscribed); err != nil {
		return err
	}
	return s.markEveryComment(ctx, sub, userID, true)
}

func (s *Service) markEveryComment(ctx context.Context, sub Subject, userID uuid.UUID, on bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE conv_subscriptions SET every_comment = $5
		WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4 AND every_comment <> $5`,
		sub.Project.ID, sub.Kind, sub.Key, userID, on)
	return err
}

// EveryComment dice si la persona sigue el sujeto y pidió cada comentario.
func (s *Service) EveryComment(ctx context.Context, sub Subject, userID uuid.UUID) (bool, error) {
	var on bool
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM conv_subscriptions
		WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4 AND state = 'subscribed' AND every_comment)`,
		sub.Project.ID, sub.Kind, sub.Key, userID).Scan(&on)
	return on, err
}

// everyCommentFollowers son quienes siguen el sujeto y pidieron cada comentario.
func (s *Service) everyCommentFollowers(ctx context.Context, sub Subject) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id FROM conv_subscriptions
		WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND state = 'subscribed' AND every_comment
		ORDER BY created_at, user_id`, sub.Project.ID, sub.Kind, sub.Key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CopyEveryComment lleva la marca de quienes la tenían en `from` a sus suscripciones de `to`: al transferir un issue, la
// suscripción se muda entera.
func (s *Service) CopyEveryComment(ctx context.Context, from, to Subject) error {
	ids, err := s.everyCommentFollowers(ctx, from)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.markEveryComment(ctx, to, id, true); err != nil {
			return err
		}
	}
	return nil
}
