package aparatos

// Los agentes de un vistazo: a cargo de quién están, cuándo se usaron, a qué llegan y qué tienen pendiente. Quién ve a cuáles
// es la misma regla que en las credenciales (accounts): la persona, los suyos y los de las organizaciones donde es dueña; un
// agente, solo a sí mismo. De lo que hay en proyectos que quien mira no ve no sale ni el nombre ni la cuenta.

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/rls"
)

// Reach es un sitio al que llega un agente por un rol suyo: un proyecto («org/nombre») o una organización.
type Reach struct {
	Name string
	Role authz.Role
}

// Pending es lo que un agente tiene a medias.
type Pending struct {
	Issues    int // abiertos asignados a él
	Queue     int // tomados de la cola ahora
	Proposals int // suyas sin unir ni cerrar
	Reviews   int // propuestas que le pidieron revisar
	Questions int // preguntas suyas sin contestar
}

// AgentSummary es un agente de un vistazo.
type AgentSummary struct {
	ID          uuid.UUID
	Handle      string
	DisplayName string
	Responsible string // «@persona» o el nombre corto de la organización
	Org         string // nombre corto de la organización responsable; vacío: de una persona
	Disabled    bool
	PausedAt    time.Time // cero: sin pausa
	HaltedAt    time.Time // cero: sin parar
	HaltReason  string
	LastUsed    time.Time // cero: nunca se usó ninguna credencial
	Credentials int       // tokens y sesiones que siguen vigentes
	ExpiresNext time.Time // cuándo vence el primer token vigente sin sucesor; cero: ninguno
	Orgs        []Reach
	Projects    []Reach
	Pending     Pending
	// TransferTo es a quién se le pidió responder por él y no ha contestado; solo para quien responde hoy y el propio agente.
	TransferTo    string
	TransferUntil time.Time
}

// Agents son los agentes que quien pide ve, por nombre; con org, solo los de esa organización.
func (s *Service) Agents(ctx context.Context, v Viewer, org string) ([]AgentSummary, error) {
	if !Allowed(ctx, s.az, v.Actor) {
		return nil, ErrForbidden
	}
	accs, err := s.accounts(ctx, v)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, a := range accs {
		if a.agent {
			ids = append(ids, a.id)
		}
	}
	found, err := s.Summaries(ctx, v.Actor, ids)
	if err != nil {
		return nil, err
	}
	out := make([]AgentSummary, 0, len(found))
	for _, x := range found {
		if org == "" || strings.EqualFold(x.Org, org) {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Handle < out[j].Handle })
	return out, nil
}

// Summaries resume esos agentes para viewer. No decide quién puede verlos: los ids ya vienen autorizados (Agents, o las
// páginas de agentes con authz.AgentManage).
func (s *Service) Summaries(ctx context.Context, viewer authz.Actor, ids []uuid.UUID) (map[uuid.UUID]AgentSummary, error) {
	out := map[uuid.UUID]AgentSummary{}
	if len(ids) == 0 {
		return out, nil
	}
	ctx = rls.Maintenance(ctx, "agentes de un vistazo: cruzan organizaciones; lo que se enseña se filtra por lo que ve quien mira") // idioma: no
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.handle, u.display_name, COALESCE('@' || r.handle, o.slug, ''), COALESCE(o.slug, ''),
			u.disabled_at IS NOT NULL, u.paused_at, u.halted_at, u.halt_reason
		FROM users u
		LEFT JOIN users r ON r.id = u.responsible_user_id
		LEFT JOIN organizations o ON o.id = u.responsible_org_id
		WHERE u.id = ANY($1) AND u.kind = 'agent' AND u.deleted_at IS NULL`, ids)
	if err != nil {
		return nil, err
	}
	var x AgentSummary
	var paused, halted pgtype.Timestamptz
	if _, err := pgx.ForEachRow(rows, []any{&x.ID, &x.Handle, &x.DisplayName, &x.Responsible, &x.Org, &x.Disabled, &paused, &halted, &x.HaltReason}, func() error {
		y := x
		y.HaltReason = claves.Redact(y.HaltReason)
		y.PausedAt = paused.Time
		if !paused.Valid {
			y.PausedAt = time.Time{}
		}
		if halted.Valid {
			y.HaltedAt = halted.Time
		}
		out[y.ID] = y
		return nil
	}); err != nil {
		return nil, err
	}
	for _, read := range []func(context.Context, []uuid.UUID, map[uuid.UUID]AgentSummary) error{s.agentUse, s.agentOrgs(viewer)} {
		if err := read(ctx, ids, out); err != nil {
			return nil, err
		}
	}
	if err := s.agentTransfers(ctx, viewer, ids, out); err != nil {
		return nil, err
	}
	return out, s.agentProjects(ctx, viewer, ids, out)
}

// agentTransfers apunta el traspaso de responsable sin contestar (accounts/agentes_traspaso.go).
func (s *Service) agentTransfers(ctx context.Context, viewer authz.Actor, ids []uuid.UUID, out map[uuid.UUID]AgentSummary) error {
	rows, err := s.pool.Query(ctx, `SELECT a.id, u.handle, t.expires_at FROM agent_transfers t
		JOIN users a ON a.id = t.agent_id AND a.disabled_at IS NULL AND a.responsible_user_id = t.from_user
		JOIN users u ON u.id = t.to_user
		WHERE t.agent_id = ANY($1) AND t.outcome = '' AND t.expires_at > now() AND (t.from_user = $2 OR a.id = $2)`, ids, viewer.ID)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var to string
	var until time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &to, &until}, func() error {
		if x, ok := out[id]; ok {
			x.TransferTo, x.TransferUntil = to, until
			out[id] = x
		}
		return nil
	})
	return err
}

func (s *Service) agentUse(ctx context.Context, ids []uuid.UUID, out map[uuid.UUID]AgentSummary) error {
	// Un token ya rotado no avisa de que vence: su sucesor está. Una sesión sin token de refresco vivo no cuenta (Item.Expired).
	rows, err := s.pool.Query(ctx, `SELECT user_id, count(*) FILTER (WHERE live)::int, max(last_used_at),
			min(expires_at) FILTER (WHERE live AND NOT replaced) FROM (
			SELECT user_id, revoked_at IS NULL AND expires_at > now() AS live, last_used_at, expires_at,
				EXISTS (SELECT 1 FROM api_tokens n WHERE n.rotated_from = t.id AND n.revoked_at IS NULL) AS replaced
			FROM api_tokens t WHERE user_id = ANY($1)
			UNION ALL
			SELECT user_id, revoked_at IS NULL AND (created_at > now() - $2::interval
					OR EXISTS (SELECT 1 FROM oauth_tokens k WHERE k.grant_id = g.id AND k.revoked_at IS NULL AND k.expires_at > now())),
				last_used_at, NULL::timestamptz, false
			FROM oauth_grants g WHERE user_id = ANY($1) AND runner_id IS NULL
		) c GROUP BY user_id`, ids, pairingWindow)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var n int
	var last, expires pgtype.Timestamptz
	_, err = pgx.ForEachRow(rows, []any{&id, &n, &last, &expires}, func() error {
		if x, ok := out[id]; ok {
			x.Credentials = n
			if expires.Valid {
				x.ExpiresNext = expires.Time
			}
			if last.Valid {
				x.LastUsed = last.Time
			}
			out[id] = x
		}
		return nil
	})
	return err
}

// agentOrgs apunta las organizaciones donde el agente tiene papel y quien mira también es miembro.
func (s *Service) agentOrgs(viewer authz.Actor) func(context.Context, []uuid.UUID, map[uuid.UUID]AgentSummary) error {
	return func(ctx context.Context, ids []uuid.UUID, out map[uuid.UUID]AgentSummary) error {
		rows, err := s.pool.Query(ctx, `SELECT m.user_id, o.id, o.slug, m.role FROM org_members m JOIN organizations o ON o.id = m.org_id
			WHERE m.user_id = ANY($1) ORDER BY o.slug`, ids)
		if err != nil {
			return err
		}
		type row struct {
			agent, org uuid.UUID
			slug, role string
		}
		var all []row
		var r row
		if _, err := pgx.ForEachRow(rows, []any{&r.agent, &r.org, &r.slug, &r.role}, func() error {
			all = append(all, r)
			return nil
		}); err != nil {
			return err
		}
		mine := map[uuid.UUID]bool{}
		for _, r := range all {
			seen, known := mine[r.org]
			if !known {
				person := viewer
				person.Token = nil
				role, err := s.az.OrgRole(ctx, person, r.org)
				if err != nil {
					return err
				}
				seen = role != authz.RoleNone && (viewer.Token == nil || !viewer.Token.DenyOrgs[r.org])
				mine[r.org] = seen
			}
			if x, ok := out[r.agent]; ok && seen {
				x.Orgs = append(x.Orgs, Reach{Name: r.slug, Role: authz.Role(r.role)})
				out[r.agent] = x
			}
		}
		return nil
	}
}

// agentProjects apunta los accesos directos o por equipo y lo pendiente, solo de proyectos que quien mira ve.
func (s *Service) agentProjects(ctx context.Context, viewer authz.Actor, ids []uuid.UUID, out map[uuid.UUID]AgentSummary) error {
	type row struct {
		agent, project uuid.UUID
		what, value    string
		n              int
	}
	var all []row
	var projects []uuid.UUID
	rows, err := s.pool.Query(ctx, `WITH mio AS (
			SELECT user_id, project_id, role FROM project_roles_live WHERE user_id = ANY($1)
			UNION ALL
			SELECT t.user_id, pr.project_id, pr.role FROM project_roles_live pr JOIN team_reach t ON t.team_id = pr.team_id WHERE t.user_id = ANY($1)
		)
		SELECT m.user_id, m.project_id, 'rol', o.slug || '/' || p.slug || ' ' || m.role, 1
			FROM mio m JOIN projects p ON p.id = m.project_id JOIN organizations o ON o.id = p.org_id
		UNION ALL
		SELECT a.user_id, i.project_id, 'issues', '', count(*)::int FROM issue_assignees a JOIN issues i ON i.id = a.issue_id
			WHERE a.user_id = ANY($1) AND i.state = 'open' GROUP BY a.user_id, i.project_id
		UNION ALL
		SELECT holder_user, project_id, 'cola', '', count(*)::int FROM issue_queue
			WHERE holder_user = ANY($1) AND expires_at > now() GROUP BY holder_user, project_id
		UNION ALL
		SELECT author_id, project_id, 'propuestas', '', count(*)::int FROM proposals
			WHERE author_id = ANY($1) AND state = 'open' GROUP BY author_id, project_id
		UNION ALL
		SELECT r.user_id, r.project_id, 'revisiones', '', count(*)::int FROM proposal_review_requests r
			JOIN proposals p ON p.project_id = r.project_id AND p.number = r.number
			WHERE r.user_id = ANY($1) AND p.state = 'open' GROUP BY r.user_id, r.project_id
		UNION ALL
		SELECT asker, project_id, 'preguntas', '', count(*)::int FROM agent_questions
			WHERE asker = ANY($1) AND state = 'waiting' AND expires_at > now() GROUP BY asker, project_id`, ids)
	if err != nil {
		return err
	}
	var r row
	if _, err := pgx.ForEachRow(rows, []any{&r.agent, &r.project, &r.what, &r.value, &r.n}, func() error {
		all = append(all, r)
		if !slices.Contains(projects, r.project) {
			projects = append(projects, r.project)
		}
		return nil
	}); err != nil {
		return err
	}
	visible, err := s.az.VisibleAmong(ctx, viewer, projects)
	if err != nil {
		return err
	}
	can := make(map[uuid.UUID]bool, len(visible))
	for _, p := range visible {
		can[p.ID] = true
	}
	for _, r := range all {
		x, ok := out[r.agent]
		if !ok || !can[r.project] {
			continue
		}
		switch r.what {
		case "rol":
			name, role, _ := strings.Cut(r.value, " ")
			if i := slices.IndexFunc(x.Projects, func(y Reach) bool { return y.Name == name }); i >= 0 {
				x.Projects[i].Role = authz.MaxRole(x.Projects[i].Role, authz.Role(role))
			} else {
				x.Projects = append(x.Projects, Reach{Name: name, Role: authz.Role(role)})
			}
		case "issues":
			x.Pending.Issues += r.n
		case "cola":
			x.Pending.Queue += r.n
		case "propuestas":
			x.Pending.Proposals += r.n
		case "revisiones":
			x.Pending.Reviews += r.n
		case "preguntas":
			x.Pending.Questions += r.n
		}
		out[r.agent] = x
	}
	for id, x := range out {
		sort.Slice(x.Projects, func(i, j int) bool { return x.Projects[i].Name < x.Projects[j].Name })
		out[id] = x
	}
	return nil
}
