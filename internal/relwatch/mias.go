package relwatch

import (
	"context"

	"github.com/google/uuid"
)

// Watched es lo que una persona vigila en un proyecto.
type Watched struct {
	Project  uuid.UUID
	Releases bool
	Markers  []string // los marcadores móviles, por nombre
}

const maxMine = 2000 // filas; el tope por persona es MaxTotal en cada organización

// Mine son los proyectos donde la persona vigila algo. No comprueba permisos: eso lo hace quien llama. ctx tiene que ver todas
// las organizaciones.
func (s *Service) Mine(ctx context.Context, user uuid.UUID) ([]Watched, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id, marker FROM release_watches WHERE user_id = $1 ORDER BY project_id, marker LIMIT $2`, user, maxMine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Watched
	for rows.Next() {
		var project uuid.UUID
		var marker string
		if err := rows.Scan(&project, &marker); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Project != project {
			out = append(out, Watched{Project: project})
		}
		w := &out[len(out)-1]
		if marker == "" {
			w.Releases = true
		} else {
			w.Markers = append(w.Markers, marker)
		}
	}
	return out, rows.Err()
}
