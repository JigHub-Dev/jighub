package community

// Qué proyectos traen política de seguridad (SECURITY.md), varios a la vez (internal/estadoseg).

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// securityPolicyKey es la clave de la política de seguridad en CommunityFiles.
const securityPolicyKey = "seguridad"

// SecurityPolicies es la ruta de la política de seguridad de cada uno de esos proyectos que la trae, con las mismas rutas
// que RootFiles y el mismo orden de preferencia que FindCommunityFiles. Lo heredado del proyecto `perfil` lo decide quien
// llama.
func (s *Service) SecurityPolicies(ctx context.Context, projects []uuid.UUID) (map[uuid.UUID]string, error) {
	var names []string
	for _, f := range CommunityFiles {
		if f.Key == securityPolicyKey {
			names = f.Names
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT project_id, path FROM path_current
		WHERE project_id = ANY($1::uuid[]) AND live AND lower(path) = ANY($2::text[])
			AND (position('/' in path) = 0 OR path LIKE '.jighub/%' OR path LIKE 'docs/%' OR path LIKE '.github/%')
		ORDER BY project_id, path`, projects, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[uuid.UUID]map[string]string{}
	for rows.Next() {
		var project uuid.UUID
		var path string
		if err := rows.Scan(&project, &path); err != nil {
			return nil, err
		}
		if found[project] == nil {
			found[project] = map[string]string{}
		}
		found[project][strings.ToLower(path)] = path
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[uuid.UUID]string{}
	for project, root := range found {
		for _, f := range FindCommunityFiles(root) {
			if f.Key == securityPolicyKey && f.Present {
				out[project] = f.Path
			}
		}
	}
	return out, nil
}
