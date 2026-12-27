package community

// Agentes públicos para descubrir (docs/diseno/AGENTES-PUBLICOS.md): los que su responsable publicó y tienen cambios en verde en
// proyectos públicos. El orden lo da cuánta gente distinta aceptó su trabajo, nunca cuántos cambios o comentarios hizo.

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

// AgentDays es la ventana del directorio de agentes: lo verificado en los últimos tres meses.
const AgentDays = 90

// agentProjectsShown es cuántos proyectos se nombran de cada agente.
const agentProjectsShown = 3

// PublicAgent es un agente del directorio.
type PublicAgent struct {
	Handle, DisplayName, Bio string
	Model                    string // declarado por su responsable, sin comprobar
	Responsible              string // vacío si es una persona que oculta su perfil
	ResponsibleIsOrg         bool
	AcceptedBy               int      // personas distintas de su responsable que revisaron en «ok» o unieron su trabajo
	Projects                 int      // proyectos públicos con cambios suyos en verde
	In                       []string // «organización/proyecto», hasta tres, por orden alfabético
}

// Solo cuentas publicadas y en pie. Las de una organización privada no tienen perfil público (users.agent_public no basta).
const publicAgentsSQL = `
SELECT u.id, u.handle, u.display_name, u.bio, u.declared_model,
       CASE WHEN coalesce(r.profile_hidden, false) THEN '' ELSE coalesce(r.handle, o.slug, '') END, o.id IS NOT NULL
FROM users u
LEFT JOIN users r ON r.id = u.responsible_user_id
LEFT JOIN organizations o ON o.id = u.responsible_org_id
WHERE u.kind = 'agent' AND u.agent_public AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
  AND r.disabled_at IS NULL AND r.quarantined_at IS NULL AND NOT coalesce(o.private, false)
  AND ($1 = '' OR u.handle ILIKE '%' || $1 || '%' OR u.display_name ILIKE '%' || $1 || '%' OR u.bio ILIKE '%' || $1 || '%')`

// Los @N salen de mineSet (stats.go): $1 nombres de los agentes, $2 proyectos públicos, $3 desde cuándo. Cuenta lo que sigue
// en el tronco y un verde cubre. «Aceptado» es de una persona que no responde por el agente: ni su responsable ni, si responde
// una organización, sus miembros.
var agentWorkSQL = `
WITH g AS (SELECT project_id, max(tip) AS gt FROM verify_runs WHERE ok AND project_id = ANY($2) GROUP BY project_id),
mine AS (` + landsOf + ` AND t.landed_at > $3),
hechos AS (
	SELECT m.project_id, m.tx, ca.author_id, ca.merger_id
	FROM mine m
	JOIN g ON g.project_id = m.project_id AND m.tx <= g.gt
	JOIN change_authors ca ON ca.project_id = m.project_id AND ca.tx = m.tx
	WHERE NOT m.rv
), aceptado AS (
	SELECT h.author_id, lr.reviewer_id AS quien FROM hechos h
	JOIN land_reviews lr ON lr.project_id = h.project_id AND lr.tx = h.tx AND lr.state = 'ok' AND lr.reviewer_kind = 'user' AND lr.withdrawn_at IS NULL
	UNION
	SELECT h.author_id, h.merger_id FROM hechos h WHERE h.merger_id IS NOT NULL
), ajenas AS (
	SELECT a.author_id, count(*) AS n
	FROM aceptado a
	JOIN users au ON au.id = a.author_id
	JOIN users q ON q.id = a.quien AND q.kind = 'person' AND q.disabled_at IS NULL
	WHERE q.id IS DISTINCT FROM au.responsible_user_id
	  AND NOT EXISTS (SELECT 1 FROM org_members om WHERE om.org_id = au.responsible_org_id AND om.user_id = q.id)
	GROUP BY a.author_id
)
SELECT h.author_id, coalesce(max(j.n), 0)::int, array_agg(DISTINCT o.slug || '/' || p.slug ORDER BY o.slug || '/' || p.slug)
FROM hechos h
JOIN projects p ON p.id = h.project_id
JOIN organizations o ON o.id = p.org_id
LEFT JOIN ajenas j ON j.author_id = h.author_id
GROUP BY h.author_id`

// PublicAgents lista los agentes públicos con trabajo verificado, en orden. text filtra por nombre o biografía.
func (s *Service) PublicAgents(ctx context.Context, text string) ([]PublicAgent, error) {
	ctx = rls.Maintenance(ctx, "directorio de agentes: solo agentes y proyectos públicos") // idioma: no
	rows, err := s.pool.Query(ctx, publicAgentsSQL, likeEscape(strings.ToLower(strings.TrimSpace(text))))
	if err != nil {
		return nil, err
	}
	all := map[uuid.UUID]PublicAgent{}
	var handles []string
	var (
		id uuid.UUID
		a  PublicAgent
	)
	if _, err := pgx.ForEachRow(rows, []any{&id, &a.Handle, &a.DisplayName, &a.Bio, &a.Model, &a.Responsible, &a.ResponsibleIsOrg}, func() error {
		all[id] = a
		handles = append(handles, a.Handle)
		return nil
	}); err != nil {
		return nil, err
	}
	if len(handles) == 0 {
		return nil, nil
	}
	rows, err = s.pool.Query(ctx, `SELECT p.id FROM projects p WHERE `+publicProject)
	if err != nil {
		return nil, err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(projects) == 0 {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, agentWorkSQL, handles, projects, time.Now().AddDate(0, 0, -AgentDays))
	if err != nil {
		return nil, err
	}
	var (
		accepted int
		in       []string
		out      []PublicAgent
	)
	if _, err := pgx.ForEachRow(rows, []any{&id, &accepted, &in}, func() error {
		found, ok := all[id]
		if !ok {
			return nil // un cambio de otro agente que no salió en el filtro
		}
		found.AcceptedBy, found.Projects = accepted, len(in)
		found.In = slices.Clone(in[:min(len(in), agentProjectsShown)])
		out = append(out, found)
		return nil
	}); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b PublicAgent) int {
		return cmp.Or(cmp.Compare(b.AcceptedBy, a.AcceptedBy), cmp.Compare(b.Projects, a.Projects), strings.Compare(a.Handle, b.Handle))
	})
	return out, nil
}
