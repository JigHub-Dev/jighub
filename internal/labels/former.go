package labels

// Los nombres que una etiqueta absorbió al fusionar (label_merges): lo que nombra la vieja y no se reescribe (webhooks de la
// organización, vistas de tableros, plantillas de issue) la sigue encontrando en la de destino.

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// maxFormer son los nombres viejos que se leen de un proyecto, los más recientes primero.
const maxFormer = 200

// Is dice si name nombra esta etiqueta: su nombre o el de una que se fusionó en ella.
func (l Label) Is(name string) bool {
	return strings.EqualFold(l.Name, name) || slices.ContainsFunc(l.Formerly, func(f string) bool { return strings.EqualFold(f, name) })
}

// former devuelve por etiqueta los nombres viejos del proyecto. El que el proyecto volvió a usar en otra ya no cuenta.
func (s *Service) former(ctx context.Context, project uuid.UUID) (map[uuid.UUID][]string, error) {
	if s.conv == nil || s.conv.Pool() == nil {
		return nil, nil
	}
	rows, err := s.conv.Pool().Query(ctx, `SELECT m.label_id, m.old_name FROM label_merges m
WHERE m.project_id = $1 AND NOT EXISTS (SELECT 1 FROM labels n WHERE n.project_id = m.project_id AND lower(n.name) = lower(m.old_name))
ORDER BY m.merged_at DESC LIMIT $2`, project, maxFormer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}

// FormerNames son los nombres viejos de esas etiquetas en el proyecto.
func (s *Service) FormerNames(ctx context.Context, project uuid.UUID, ids []uuid.UUID) ([]string, error) {
	m, err := s.former(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		out = append(out, m[id]...)
	}
	return out, nil
}
