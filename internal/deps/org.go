package deps

// Los avisos abiertos de varios proyectos a la vez (la vista de una organización, docs/diseno/DEPENDENCIAS.md). Quien llama
// decide los proyectos: solo aquellos cuyos avisos puede ver (project.land). Aquí no se lee ni se cuenta nada de ningún otro.

import (
	"context"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxOrgProjects es cuántos proyectos se juntan; lo que pasa se dice.
	MaxOrgProjects = 500
	// MaxOrgAlerts es cuántos avisos se devuelven como mucho, los más graves.
	MaxOrgAlerts = 1000
)

// OrgAlert es un aviso abierto y de qué proyecto es.
type OrgAlert struct {
	Project   uuid.UUID
	ID        uuid.UUID
	Ecosystem string
	Name      string
	Version   string
	VulnID    string
	Summary   string
	Severity  string // critical | high | medium | low, o vacío sin clasificar
	FixedIn   string
	URL       string
	SinceTx   uint64
	FirstSeen time.Time
}

// OrgCount son los avisos abiertos de un proyecto por gravedad.
type OrgCount struct {
	Project                              uuid.UUID
	Critical, High, Medium, Low, Unknown int
}

// Total es la suma.
func (c OrgCount) Total() int { return c.Critical + c.High + c.Medium + c.Low + c.Unknown }

// OrgAlerts devuelve los avisos abiertos de esos proyectos, los más graves primero y, a igual gravedad, los más antiguos.
// severity ("", critical, high, medium, low o unknown) filtra. ctx lleva la organización.
func (s *Service) OrgAlerts(ctx context.Context, projects []uuid.UUID, severity string, limit int) ([]OrgAlert, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT project_id, id, ecosystem, name, version, vuln_id, summary, severity, fixed_in, url, first_tx, first_seen_at
		FROM deps_alert
		WHERE project_id = ANY($1::uuid[]) AND resolved_at IS NULL AND dismissed_at IS NULL
		  AND ($2::text = '' OR coalesce(nullif(severity, ''), 'unknown') = $2)
		ORDER BY CASE severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END DESC,
			first_seen_at, project_id, id
		LIMIT $3`, projects, severity, min(max(limit, 1), MaxOrgAlerts))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrgAlert
	for rows.Next() {
		var a OrgAlert
		var tx int64
		if err := rows.Scan(&a.Project, &a.ID, &a.Ecosystem, &a.Name, &a.Version, &a.VulnID, &a.Summary, &a.Severity, &a.FixedIn, &a.URL, &tx, &a.FirstSeen); err != nil {
			return nil, err
		}
		a.SinceTx = uint64(tx)
		out = append(out, a)
	}
	return out, rows.Err()
}

// OrgCounts cuenta los avisos abiertos de cada proyecto que tiene alguno, los peores primero.
func (s *Service) OrgCounts(ctx context.Context, projects []uuid.UUID) ([]OrgCount, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT project_id,
			count(*) FILTER (WHERE severity = 'critical')::int AS c, count(*) FILTER (WHERE severity = 'high')::int AS h,
			count(*) FILTER (WHERE severity = 'medium')::int AS m, count(*) FILTER (WHERE severity = 'low')::int AS l,
			count(*) FILTER (WHERE severity NOT IN ('critical', 'high', 'medium', 'low'))::int AS u
		FROM deps_alert
		WHERE project_id = ANY($1::uuid[]) AND resolved_at IS NULL AND dismissed_at IS NULL
		GROUP BY project_id
		ORDER BY c DESC, h DESC, m DESC, l DESC, u DESC, project_id`, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrgCount
	for rows.Next() {
		var c OrgCount
		if err := rows.Scan(&c.Project, &c.Critical, &c.High, &c.Medium, &c.Low, &c.Unknown); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Unchecked dice, por proyecto, los ecosistemas que usa sin revisar (reviewed): su base no se ha descargado, está vieja o el
// proyecto no se ha recalculado desde que llegó; de uno archivado, solo los que nunca se compararon. Cero avisos de ellos no
// quiere decir nada.
func (s *Service) Unchecked(ctx context.Context, projects []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	if len(projects) == 0 {
		return out, nil
	}
	synced, err := s.base(s.Q).Synced(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT f.project_id, f.ecosystem, coalesce(d.osv_sync, ''), p.archived_at IS NOT NULL
		FROM deps_file f JOIN projects p ON p.id = f.project_id LEFT JOIN deps_state d ON d.project_id = f.project_id
		WHERE f.project_id = ANY($1::uuid[]) AND f.packages > 0 AND f.ecosystem <> ''
		ORDER BY 1, 2`, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var eco, mark string
		var archived bool
		if err := rows.Scan(&id, &eco, &mark, &archived); err != nil {
			return nil, err
		}
		if _, ok := reviewed(mark, eco, synced, archived); !ok {
			out[id] = append(out[id], eco)
		}
	}
	return out, rows.Err()
}

// Computed dice de qué proyectos se leyeron y revisaron ya las dependencias: sin eso, cero avisos no quiere decir nada.
func (s *Service) Computed(ctx context.Context, projects []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(projects) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT project_id FROM deps_state WHERE project_id = ANY($1::uuid[]) AND tx > 0`, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	pending, err := s.Unchecked(ctx, projects)
	if err != nil {
		return nil, err
	}
	for id := range pending {
		delete(out, id)
	}
	return out, nil
}
