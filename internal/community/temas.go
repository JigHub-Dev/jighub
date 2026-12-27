package community

// Temas seguidos: los proyectos públicos nuevos de un tema aparecen en la Actividad de quien lo sigue. No manda avisos.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/textos"
)

// TopicFollowsMax es cuántos temas sigue una cuenta.
const TopicFollowsMax = 50

// ErrTooManyTopics: la cuenta ya sigue el máximo.
var ErrTooManyTopics = idioma.NuevoError(textos.ComunidadDominioTopeTemas)

// ErrBadTopic: eso no puede ser el tema de ningún proyecto.
var ErrBadTopic = userError{textos.ComunidadDominioTemaNoVale}

// FollowTopic apunta el tema, con la forma que tienen los de los proyectos. Repetirlo no hace nada.
func (s *Service) FollowTopic(ctx context.Context, user uuid.UUID, topic string) error {
	ts, err := NormalizeTopics(topic)
	if err != nil || len(ts) != 1 {
		return ErrBadTopic
	}
	topic = ts[0]
	followed, err := s.FollowedTopics(ctx, user)
	if err != nil {
		return err
	}
	for _, t := range followed {
		if t == topic {
			return nil
		}
	}
	if len(followed) >= TopicFollowsMax {
		return ErrTooManyTopics
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO topic_follows (user_id, topic) VALUES ($1, $2) ON CONFLICT DO NOTHING`, user, topic)
	return err
}

// UnfollowTopic lo quita; no pasa nada si no lo seguía.
func (s *Service) UnfollowTopic(ctx context.Context, user uuid.UUID, topic string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topic_follows WHERE user_id = $1 AND (topic = $2 OR topic = lower($2))`, user, topic)
	return err
}

// FollowedTopics son los temas de la cuenta, por orden alfabético.
func (s *Service) FollowedTopics(ctx context.Context, user uuid.UUID) ([]string, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT topic FROM topic_follows WHERE user_id = $1 ORDER BY topic`, user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// TopicProject es un proyecto público de un tema, para su feed.
type TopicProject struct {
	OrgSlug, ProjectSlug, Description string
	CreatedAt                         time.Time
}

// NewInTopic son los proyectos públicos de un tema, los más nuevos primero.
func (s *Service) NewInTopic(ctx context.Context, topic string, limit int) ([]TopicProject, error) {
	rows, err := s.pool.Query(rls.Maintenance(ctx, "feed de un tema: solo públicos"), // idioma: no
		`
		SELECT o.slug, p.slug, p.description, p.created_at FROM projects p JOIN organizations o ON o.id = p.org_id
		WHERE $1 = ANY(p.topics) AND `+publicProject+` AND p.archived_at IS NULL
		ORDER BY p.created_at DESC, p.id LIMIT $2`, topic, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TopicProject])
}
