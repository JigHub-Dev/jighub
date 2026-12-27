package labels

// Los nombres que una etiqueta absorbió al fusionar (label_merges): lo que nombra la vieja y no se reescribe (webhooks de la
// organización, plantillas de issue) la sigue encontrando en la de destino.

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/db"
)

// maxFormer son los nombres viejos que se leen de cada etiqueta, los más recientes primero.
const maxFormer = 200

// Is dice si name nombra esta etiqueta: su nombre o el de una que se fusionó en ella.
func (l Label) Is(name string) bool {
	return strings.EqualFold(l.Name, name) || slices.ContainsFunc(l.Formerly, func(f string) bool { return strings.EqualFold(f, name) })
}

// former devuelve los nombres viejos de cada una de esas etiquetas en el proyecto. El que el proyecto volvió a usar en otra ya
// no cuenta.
func (s *Service) former(ctx context.Context, project uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	all, err := s.formerAcross(ctx, []uuid.UUID{project}, ids)
	return all[project], err
}

// formerAcross es former en varios proyectos a la vez: una etiqueta de la organización puede llamarse antes distinto en cada uno.
func (s *Service) formerAcross(ctx context.Context, projects, ids []uuid.UUID) (map[uuid.UUID]map[uuid.UUID][]string, error) {
	if s.conv == nil || s.conv.Pool() == nil || len(ids) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.conv.Pool()}.Query(ctx, `SELECT project_id, label_id, old_name FROM (
SELECT m.project_id, m.label_id, m.old_name, row_number() OVER (PARTITION BY m.project_id, m.label_id ORDER BY m.merged_at DESC) AS n FROM label_merges m
WHERE m.project_id = ANY($1) AND m.label_id = ANY($2)
AND NOT EXISTS (SELECT 1 FROM labels l WHERE l.project_id = m.project_id AND lower(l.name) = lower(m.old_name))
) x WHERE n <= $3 ORDER BY project_id, label_id, n`, projects, ids, maxFormer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]map[uuid.UUID][]string{}
	for rows.Next() {
		var project, id uuid.UUID
		var name string
		if err := rows.Scan(&project, &id, &name); err != nil {
			return nil, err
		}
		if out[project] == nil {
			out[project] = map[uuid.UUID][]string{}
		}
		out[project][id] = append(out[project][id], name)
	}
	return out, rows.Err()
}

// FormerByLabel son los nombres viejos de cada una de esas etiquetas en el proyecto (lo que va en Label.Formerly).
func (s *Service) FormerByLabel(ctx context.Context, project uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	return s.former(ctx, project, ids)
}

// FormerNames son los nombres viejos de esas etiquetas en el proyecto.
func (s *Service) FormerNames(ctx context.Context, project uuid.UUID, ids []uuid.UUID) ([]string, error) {
	m, err := s.former(ctx, project, ids)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		out = append(out, m[id]...)
	}
	return out, nil
}
