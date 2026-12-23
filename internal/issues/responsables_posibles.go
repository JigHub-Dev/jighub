package issues

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
)

// Las cuentas que cumplen la misma regla que involved (assign.go): miembros de la organización y sus agentes, quien tiene un
// rol en el proyecto (suyo o de un equipo), quien escribió algo en él y los agentes de cualquiera de ellos. Si la regla
// cambia allí, cambia aquí.
const accountsAssignableSQL = `
WITH cercanos AS (
    SELECT m.user_id AS id FROM org_members m WHERE m.org_id = $1
    UNION SELECT a.id FROM users a WHERE a.responsible_org_id = $1 AND a.kind = 'agent'
    UNION SELECT pr.user_id FROM project_roles_live pr WHERE pr.project_id = $2 AND pr.user_id IS NOT NULL
    UNION SELECT tm.user_id FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = $2
    UNION SELECT c.author_id FROM conv_comments c
        WHERE c.project_id = $2 AND c.author_id IS NOT NULL AND c.deleted_at IS NULL AND c.pending_by IS NULL
), todos AS (
    SELECT id FROM cercanos
    UNION SELECT a.id FROM cercanos c JOIN users o ON o.id = c.id AND o.kind <> 'agent'
        JOIN users a ON a.responsible_user_id = o.id AND a.kind = 'agent'
)
SELECT u.handle, u.display_name, u.kind FROM todos t JOIN users u ON u.id = t.id WHERE u.disabled_at IS NULL`

// Los agentes sin cuenta solo se conocen por sus lands. Si el nombre es el de una cuenta, manda la cuenta (resolveAssignee).
const agentsAssignableSQL = `
SELECT t.name FROM trunk_counts t
WHERE t.project_id = $1 AND t.kind = 'agent' AND t.name NOT IN ('', 'jig', 'jigd')
    AND NOT EXISTS (SELECT 1 FROM users u WHERE lower(u.handle) = lower(t.name) AND u.disabled_at IS NULL)`

// AssigneeOptions lista a quién se puede poner de responsable en el proyecto, por nombre. prefix, si va, deja los que empiezan
// así, en el nombre de cuenta o en el visible.
func (s *Service) AssigneeOptions(ctx context.Context, p conv.Project, prefix string) ([]Candidate, error) {
	prefix = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(prefix), "@"))
	matches := func(c Candidate) bool {
		return strings.HasPrefix(strings.ToLower(c.Name), prefix) || strings.HasPrefix(strings.ToLower(c.DisplayName), prefix)
	}
	rows, err := s.pool.Query(ctx, accountsAssignableSQL, p.OrgID, p.ID)
	if err != nil {
		return nil, err
	}
	accounts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Candidate, error) {
		c := Candidate{Kind: "person", Account: true}
		var kind string
		err := row.Scan(&c.Name, &c.DisplayName, &kind)
		if kind == "agent" {
			c.Kind = "agent"
		}
		return c, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, agentsAssignableSQL, p.ID)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := []Candidate{}
	for _, c := range accounts {
		if matches(c) {
			out = append(out, c)
		}
	}
	for _, n := range names {
		if c := (Candidate{Name: n, Kind: "agent"}); matches(c) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(x, y Candidate) int { return strings.Compare(x.Name, y.Name) })
	return out, nil
}
