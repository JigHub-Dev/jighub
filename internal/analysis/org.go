package analysis

// Los resultados de seguridad abiertos de varios proyectos a la vez (internal/estadoseg). Quien llama decide los proyectos:
// solo aquellos cuyos resultados puede ver (project.land). Aquí no se lee ni se cuenta nada de ningún otro.

import (
	"context"

	"github.com/google/uuid"
)

// OpenSecurity cuenta, por proyecto y gravedad («» es sin gravedad), los resultados de seguridad sin descartar de los SARIF
// vigentes: el mismo «vigente» que markCurrent. Un proyecto sin ningún SARIF no sale; con SARIF y nada abierto sale vacío.
// ctx lleva la organización.
func (s *Service) OpenSecurity(ctx context.Context, projects []uuid.UUID) (map[uuid.UUID]map[string]int, error) {
	out := map[uuid.UUID]map[string]int{}
	if len(projects) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `WITH vigente AS (
			SELECT DISTINCT ON (project_id, tool, category) id, project_id, tool, category
			FROM analysis_report
			WHERE project_id = ANY($1::uuid[]) AND kind = $2
			ORDER BY project_id, tool, category, tx DESC, created_at DESC
		)
		SELECT r.project_id, coalesce(f.severity, ''), count(f.id)::int
		FROM vigente r
		LEFT JOIN analysis_finding f ON f.report_id = r.id AND f.project_id = r.project_id AND f.security
			AND NOT EXISTS (SELECT 1 FROM analysis_dismissal d WHERE d.project_id = f.project_id AND d.tool = r.tool
				AND d.category = r.category AND d.fingerprint = f.fingerprint)
		GROUP BY 1, 2`, projects, KindSARIF)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var project uuid.UUID
		var severity string
		var n int
		if err := rows.Scan(&project, &severity, &n); err != nil {
			return nil, err
		}
		if out[project] == nil {
			out[project] = map[string]int{}
		}
		if n > 0 {
			out[project][severity] += n
		}
	}
	return out, rows.Err()
}
