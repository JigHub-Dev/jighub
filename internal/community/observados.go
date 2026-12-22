package community

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Los proyectos que una persona observa, en bloque (docs/diseno/mis-suscripciones.md). Todo filtra por la cuenta; qué proyectos
// puede leer lo decide quien llama con authz. Solo cuentan las filas explícitas: las demás son niveles de avisos sin observar.

// WatchedMax es el tope de proyectos observados que se listan.
const WatchedMax = 10000

// Watched es un proyecto observado.
type Watched struct {
	Project   uuid.UUID
	Level     string
	UpdatedAt time.Time
}

// MyWatches son los proyectos que observa la cuenta, lo más reciente primero.
func (s *Service) MyWatches(ctx context.Context, userID uuid.UUID) ([]Watched, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id, level, updated_at FROM project_subscriptions
		WHERE user_id = $1 AND explicit ORDER BY updated_at DESC, project_id LIMIT $2`, userID, WatchedMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Watched
	for rows.Next() {
		var w Watched
		if err := rows.Scan(&w.Project, &w.Level, &w.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// SetWatchLevels cambia el nivel de los que la cuenta ya observa (no empieza a observar ninguno) y dice cuántos eran. Quien
// llama pasa solo proyectos que la cuenta puede leer.
func (s *Service) SetWatchLevels(ctx context.Context, userID uuid.UUID, projects []uuid.UUID, level string) (int, error) {
	if level != WatchAll && level != WatchExceptions && level != WatchNone {
		return 0, ErrBadInput
	}
	if len(projects) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE project_subscriptions SET level = $3, updated_at = now()
		WHERE user_id = $1 AND project_id = ANY($2) AND explicit`, userID, projects, level)
	return int(tag.RowsAffected()), err
}

// Unwatch deja de observar esos proyectos, también los que ya no se pueden leer, y dice cuántos eran. Como Watch con
// WatchOff, conserva el nivel de avisos.
func (s *Service) Unwatch(ctx context.Context, userID uuid.UUID, projects []uuid.UUID) (int, error) {
	if len(projects) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE project_subscriptions SET explicit = false, updated_at = now()
		WHERE user_id = $1 AND project_id = ANY($2) AND explicit`, userID, projects)
	return int(tag.RowsAffected()), err
}
