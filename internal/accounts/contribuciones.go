package accounts

// Contribuciones de un periodo: cuánto hizo cada miembro y cada agente dentro de una organización, por proyecto
// (/ayuda/contribuciones-de-la-organizacion). Solo lee, se calcula al pedirlo y no guarda nada.
//
// Lo que no entra, a propósito: nada de fuera de los proyectos de la organización, y nadie que no sea de ella (colaboradores
// externos, gente de paso, quien ya salió). De los agentes de un miembro solo salen los que hicieron algo aquí.

import (
	"cmp"
	"context"
	"encoding/csv"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Clases de cuenta en el informe.
const (
	ContributionPerson = "person"
	ContributionAgent  = "agent"
)

// ContributionCounts son las cifras de un periodo.
type ContributionCounts struct {
	// Changes son los cambios del tronco principal que siguen en él; Reverted, los que se revirtieron.
	Changes         int `json:"changes"`
	Reverted        int `json:"reverted"`
	ProposalsOpened int `json:"proposals_opened"`
	ProposalsMerged int `json:"proposals_merged"`
	Reviews         int `json:"reviews"`
	IssuesOpened    int `json:"issues_opened"`
	// IssuesClosed son los cerrados a mano; el que cierra un cambio ya cuenta como cambio.
	IssuesClosed int `json:"issues_closed"`
	Comments     int `json:"comments"`
	Runs         int `json:"runs"`
	// Tokens son los que la cuenta dijo haber gastado (es voluntario), de todas las clases.
	Tokens int64 `json:"tokens"`
}

// contributionColumns son las columnas de cifras del CSV, en el orden de values.
var contributionColumns = []string{"changes", "reverted", "proposals_opened", "proposals_merged", "reviews",
	"issues_opened", "issues_closed", "comments", "runs", "tokens"}

func (n ContributionCounts) values() []string {
	i := strconv.Itoa
	return []string{i(n.Changes), i(n.Reverted), i(n.ProposalsOpened), i(n.ProposalsMerged), i(n.Reviews),
		i(n.IssuesOpened), i(n.IssuesClosed), i(n.Comments), i(n.Runs), strconv.FormatInt(n.Tokens, 10)}
}

func (n *ContributionCounts) field(metric string) *int {
	switch metric {
	case "changes":
		return &n.Changes
	case "reverted":
		return &n.Reverted
	case "proposals_opened":
		return &n.ProposalsOpened
	case "proposals_merged":
		return &n.ProposalsMerged
	case "reviews":
		return &n.Reviews
	case "issues_opened":
		return &n.IssuesOpened
	case "issues_closed":
		return &n.IssuesClosed
	case "comments":
		return &n.Comments
	case "runs":
		return &n.Runs
	}
	return nil
}

func (n *ContributionCounts) put(metric string, v int64) {
	if metric == "tokens" {
		n.Tokens += v
	} else if f := n.field(metric); f != nil {
		*f += int(v)
	}
}

func (n *ContributionCounts) add(o ContributionCounts) {
	n.Changes += o.Changes
	n.Reverted += o.Reverted
	n.ProposalsOpened += o.ProposalsOpened
	n.ProposalsMerged += o.ProposalsMerged
	n.Reviews += o.Reviews
	n.IssuesOpened += o.IssuesOpened
	n.IssuesClosed += o.IssuesClosed
	n.Comments += o.Comments
	n.Runs += o.Runs
	n.Tokens += o.Tokens
}

// ContributionProject es lo hecho en un proyecto.
type ContributionProject struct {
	Project string             `json:"project"` // organización/proyecto
	Counts  ContributionCounts `json:"counts"`
}

// ContributionAccount es lo que hizo una persona o un agente.
type ContributionAccount struct {
	Account string `json:"account"`
	Kind    string `json:"kind"` // person | agent
	// Responsible es la persona que responde por el agente; vacío si responde la organización.
	Responsible string                `json:"responsible,omitempty"`
	Totals      ContributionCounts    `json:"totals"`
	Projects    []ContributionProject `json:"projects"`
}

// ContributionReport es el informe de un periodo.
type ContributionReport struct {
	Org  string    `json:"org"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"` // excluido
	// Project: el informe se ciñe a ese proyecto; vacío, a todos.
	Project string             `json:"project,omitempty"`
	Totals  ContributionCounts `json:"totals"`
	// Accounts: primero las personas y después los agentes, por orden alfabético (no es una clasificación).
	Accounts []ContributionAccount `json:"accounts"`
	// Projects son los proyectos con movimiento, sumadas las cuentas de arriba.
	Projects []ContributionProject `json:"projects"`
	// Visible son los proyectos de la organización que quien pregunta puede leer: solo de ellos se cuenta.
	Visible int `json:"visible"`
}

// WriteCSV escribe una fila por cuenta y proyecto; quien no hizo nada sale una vez, sin proyecto y a cero.
func (r ContributionReport) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write(append([]string{"account", "kind", "responsible", "project"}, contributionColumns...))
	for _, a := range r.Accounts {
		row := func(project string, n ContributionCounts) {
			_ = cw.Write(append([]string{a.Account, a.Kind, a.Responsible, project}, n.values()...))
		}
		if len(a.Projects) == 0 {
			row("", ContributionCounts{})
		}
		for _, p := range a.Projects {
			row(p.Project, p.Counts)
		}
	}
	cw.Flush()
	return cw.Error()
}

// contributionPeople: $1 la organización. `listed` sale aunque no haya hecho nada: miembros y agentes de la organización.
const contributionPeople = `
	SELECT u.id, u.handle, u.kind, coalesce(r.handle, ''), (m.user_id IS NOT NULL OR coalesce(u.responsible_org_id = $1, false))
	FROM users u
	LEFT JOIN org_members m ON m.org_id = $1 AND m.user_id = u.id
	LEFT JOIN users r ON r.id = u.responsible_user_id
	WHERE u.deleted_at IS NULL AND (m.user_id IS NOT NULL OR u.kind = 'agent' AND
		(u.responsible_org_id = $1 OR u.responsible_user_id IN (SELECT user_id FROM org_members WHERE org_id = $1)))`

// contributionRows: $1 las cuentas, $2 los proyectos, $3 los que tienen los issues encendidos, $4 y $5 el periodo.
const contributionRows = `SELECT account, project, metric, sum(n)::bigint FROM (
	SELECT a.author_id AS account, t.project_id AS project,
	       CASE WHEN EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx)
	            THEN 'reverted' ELSE 'changes' END AS metric, 1::bigint AS n
	FROM trunk_index t JOIN change_authors a ON a.project_id = t.project_id AND a.tx = t.tx
	WHERE t.kind = 'land' AND t.project_id = ANY($2) AND t.landed_at >= $4 AND t.landed_at < $5
	UNION ALL
	SELECT author_id, project_id, 'proposals_opened', 1 FROM proposals WHERE project_id = ANY($2) AND created_at >= $4 AND created_at < $5
	UNION ALL
	SELECT author_id, project_id, 'proposals_merged', 1 FROM proposals
	WHERE project_id = ANY($2) AND state = 'merged' AND merged_at >= $4 AND merged_at < $5
	UNION ALL
	SELECT reviewer_id, project_id, 'reviews', 1 FROM land_reviews WHERE project_id = ANY($2) AND created_at >= $4 AND created_at < $5
	UNION ALL
	SELECT reviewer_id, project_id, 'reviews', 1 FROM proposal_verdicts WHERE project_id = ANY($2) AND created_at >= $4 AND created_at < $5
	UNION ALL
	SELECT i.author_id, i.project_id, 'issues_opened', 1 FROM issues i
	WHERE i.project_id = ANY($3) AND i.created_at >= $4 AND i.created_at < $5 AND ` + contributionIssueShown + `
	UNION ALL
	SELECT h.user_id, i.project_id, 'issues_closed', 1 FROM issues i
	JOIN user_handles h ON h.handle = lower(i.closed_by) AND i.closed_at >= h.desde AND (h.hasta IS NULL OR i.closed_at < h.hasta)
	WHERE i.project_id = ANY($3) AND i.state = 'closed' AND i.closed_by_tx IS NULL AND i.closed_at >= $4 AND i.closed_at < $5
	  AND ` + contributionIssueShown + `
	UNION ALL
	SELECT c.author_id, c.project_id, 'comments', 1 FROM conv_comments c
	WHERE c.project_id = ANY($2) AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL
	  AND c.created_at >= $4 AND c.created_at < $5
	  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
	  -- El texto de un veredicto ya cuenta como revisión.
	  AND NOT EXISTS (SELECT 1 FROM proposal_verdicts v WHERE v.comment_id = c.id)
	UNION ALL
	SELECT actor_id, project_id, 'runs', 1 FROM task_runs WHERE project_id = ANY($2) AND created_at >= $4 AND created_at < $5
	UNION ALL
	SELECT reported_by_id, project_id, 'runs', 1 FROM change_checks WHERE project_id = ANY($2) AND updated_at >= $4 AND updated_at < $5
	UNION ALL
	SELECT account_id, project_id, 'tokens', input_tokens + output_tokens + cache_read_tokens + cache_write_tokens
	FROM agent_token_usage WHERE project_id = ANY($2) AND day >= $6::date AND day <= $7::date
) x WHERE account = ANY($1) GROUP BY 1, 2, 3`

const contributionIssueShown = `NOT EXISTS (SELECT 1 FROM conv_comments d JOIN conv_moderation m ON m.comment_id = d.id AND m.kind = 'hidden'
	WHERE d.project_id = i.project_id AND d.subject_kind = 'issue' AND d.subject_key = i.number::text AND d.role = 'description')`

// OrgContributions cuenta lo que hizo cada quien en org entre from (incluido) y to (excluido); project (nombre corto) lo ciñe
// a uno. Lo lee quien lee la auditoría de la organización (con un token, org.audit.read marcado y sin lista de proyectos), y
// solo de los proyectos que además puede leer.
func (s *Service) OrgContributions(ctx context.Context, c Caller, org store.Organization, project string, from, to time.Time) (ContributionReport, error) {
	out := ContributionReport{Org: org.Slug, From: from.UTC(), To: to.UTC(), Accounts: []ContributionAccount{}, Projects: []ContributionProject{}}
	if err := s.authorizeAudit(ctx, c, &org); err != nil {
		return out, err
	}
	visible, err := s.az.VisibleProjects(ctx, c.Actor)
	if err != nil {
		return out, err
	}
	project = strings.ToLower(strings.Trim(strings.TrimSpace(project), "/"))
	project = strings.TrimPrefix(project, strings.ToLower(org.Slug)+"/")
	names := map[uuid.UUID]string{}
	var all, issues []uuid.UUID
	for _, p := range visible {
		if p.OrgID != org.ID || project != "" && !strings.EqualFold(p.Slug, project) {
			continue
		}
		names[p.ID] = org.Slug + "/" + p.Slug
		all = append(all, p.ID)
		if !p.IssuesOff {
			issues = append(issues, p.ID)
		}
	}
	if project != "" {
		if len(all) == 0 {
			return out, errFijo(KindNotFound, textos.OrgBErrProyectoNoVisible)
		}
		out.Project = names[all[0]]
	}
	out.Visible = len(all)

	ctx = rls.WithOrg(ctx, org.ID)
	rows, err := s.pool.Query(ctx, contributionPeople, org.ID)
	if err != nil {
		return out, err
	}
	accounts := map[uuid.UUID]*ContributionAccount{}
	listed := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	var id uuid.UUID
	var handle, kind, responsible string
	var always bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &handle, &kind, &responsible, &always}, func() error {
		a := &ContributionAccount{Account: handle, Kind: ContributionPerson, Projects: []ContributionProject{}}
		if kind == "agent" {
			a.Kind, a.Responsible = ContributionAgent, responsible
		}
		accounts[id], listed[id] = a, always
		ids = append(ids, id)
		return nil
	}); err != nil {
		return out, err
	}

	byAccount := map[uuid.UUID]map[uuid.UUID]*ContributionCounts{}
	if len(ids) > 0 && len(all) > 0 {
		rows, err = s.pool.Query(ctx, contributionRows, ids, all, issues, from, to, from.UTC(), to.Add(-time.Second).UTC())
		if err != nil {
			return out, err
		}
		var account, proj uuid.UUID
		var metric string
		var n int64
		if _, err := pgx.ForEachRow(rows, []any{&account, &proj, &metric, &n}, func() error {
			if byAccount[account] == nil {
				byAccount[account] = map[uuid.UUID]*ContributionCounts{}
			}
			if byAccount[account][proj] == nil {
				byAccount[account][proj] = &ContributionCounts{}
			}
			byAccount[account][proj].put(metric, n)
			return nil
		}); err != nil {
			return out, err
		}
	}

	projects := map[uuid.UUID]*ContributionCounts{}
	for _, id := range ids {
		a := accounts[id]
		for proj, n := range byAccount[id] {
			a.Totals.add(*n)
			a.Projects = append(a.Projects, ContributionProject{Project: names[proj], Counts: *n})
			if projects[proj] == nil {
				projects[proj] = &ContributionCounts{}
			}
			projects[proj].add(*n)
		}
		if !listed[id] && len(a.Projects) == 0 {
			continue
		}
		slices.SortFunc(a.Projects, func(x, y ContributionProject) int { return strings.Compare(x.Project, y.Project) })
		out.Totals.add(a.Totals)
		out.Accounts = append(out.Accounts, *a)
	}
	slices.SortFunc(out.Accounts, func(x, y ContributionAccount) int {
		return cmp.Or(-strings.Compare(x.Kind, y.Kind), strings.Compare(x.Account, y.Account))
	})
	for proj, n := range projects {
		out.Projects = append(out.Projects, ContributionProject{Project: names[proj], Counts: *n})
	}
	slices.SortFunc(out.Projects, func(x, y ContributionProject) int { return strings.Compare(x.Project, y.Project) })
	return out, nil
}
