package community

// Resumen de un periodo de una organización: lo de resumen_periodo.go, sumado entre los proyectos que quien mira puede leer.
// Solo cuenta: los motivos y los títulos se leen en el resumen de cada proyecto. No se guarda nada, lo que la moderación
// ocultó no se cuenta y una sección apagada no suma.

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/secciones"
	"jighub/internal/store"
)

// MaxOrgPeriodProjects es cuántos proyectos con movimiento se nombran; los totales los cuentan todos.
const MaxOrgPeriodProjects = 100

// OrgPeriodCounts son las cifras de un periodo, de un proyecto o de todos.
type OrgPeriodCounts struct {
	Landed            int `json:"landed"`
	Verified          int `json:"verified"`
	Pending           int `json:"pending"`
	Reverted          int `json:"reverted"`
	IssuesOpened      int `json:"issues_opened"`
	IssuesClosed      int `json:"issues_closed"`
	DiscussionsOpened int `json:"discussions_opened"`
	DiscussionsClosed int `json:"discussions_closed"`
	Releases          int `json:"releases"`
}

// Activity ordena los proyectos: cuánto se movió cada uno.
func (c OrgPeriodCounts) Activity() int {
	return c.Landed + c.IssuesOpened + c.IssuesClosed + c.DiscussionsOpened + c.DiscussionsClosed + c.Releases
}

func (c *OrgPeriodCounts) add(o OrgPeriodCounts) {
	c.Landed += o.Landed
	c.Verified += o.Verified
	c.Pending += o.Pending
	c.Reverted += o.Reverted
	c.IssuesOpened += o.IssuesOpened
	c.IssuesClosed += o.IssuesClosed
	c.DiscussionsOpened += o.DiscussionsOpened
	c.DiscussionsClosed += o.DiscussionsClosed
	c.Releases += o.Releases
}

// OrgPeriodProject es un proyecto con movimiento en el periodo.
type OrgPeriodProject struct {
	Project string          `json:"project"` // organización/proyecto
	Counts  OrgPeriodCounts `json:"counts"`
}

// OrgPeriodRelease es una versión publicada en uno de los proyectos.
type OrgPeriodRelease struct {
	Project    string    `json:"project"`
	Tag        string    `json:"tag"`
	Title      string    `json:"title"`
	At         time.Time `json:"published_at"`
	Prerelease bool      `json:"prerelease,omitempty"`
}

// OrgPeriod es el resumen de un periodo de una organización.
type OrgPeriod struct {
	Org    string          `json:"org"`
	From   time.Time       `json:"from"`
	To     time.Time       `json:"to"` // excluido
	Totals OrgPeriodCounts `json:"totals"`
	// Visible son los proyectos que quien mira lee; Active, los que de ellos se movieron.
	Visible  int                `json:"visible"`
	Active   int                `json:"active"`
	Projects []OrgPeriodProject `json:"projects"`
	Releases []OrgPeriodRelease `json:"releases"`
	// Responses es la salud de respuesta de todos ellos juntos (salud_respuesta.go).
	Responses ResponseHealth `json:"response_health"`
}

// OrgPeriodSummary resume lo de projects, los de la organización org que quien mira puede leer (lo comprueba quien llama),
// entre from (incluido) y to (excluido).
func (s *Service) OrgPeriodSummary(ctx context.Context, org string, projects []store.Project, from, to time.Time) (OrgPeriod, error) {
	out := OrgPeriod{Org: org, From: from.UTC(), To: to.UTC(), Visible: len(projects), Projects: []OrgPeriodProject{}, Releases: []OrgPeriodRelease{}}
	var err error
	if out.Responses, err = s.ResponseHealthOf(ctx, projects, from, to); err != nil {
		return out, err
	}
	if len(projects) == 0 {
		return out, nil
	}
	names := make(map[uuid.UUID]string, len(projects))
	var all, issues, discussions []uuid.UUID
	for _, p := range projects {
		names[p.ID] = org + "/" + p.Slug
		all = append(all, p.ID)
		if !secciones.Off(p, secciones.Issues) {
			issues = append(issues, p.ID)
		}
		if !secciones.Off(p, secciones.Discussions) {
			discussions = append(discussions, p.ID)
		}
	}
	counts := map[uuid.UUID]*OrgPeriodCounts{}
	of := func(id uuid.UUID) *OrgPeriodCounts {
		if counts[id] == nil {
			counts[id] = &OrgPeriodCounts{}
		}
		return counts[id]
	}
	// each recorre las filas (proyecto, cifra) de una consulta agrupada por proyecto.
	each := func(ids []uuid.UUID, query string, set func(*OrgPeriodCounts, int)) error {
		if len(ids) == 0 {
			return nil
		}
		rows, err := s.pool.Query(ctx, query, ids, from, to)
		if err != nil {
			return err
		}
		var id uuid.UUID
		var n int
		_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error {
			set(of(id), n)
			return nil
		})
		return err
	}

	rows, err := s.pool.Query(ctx, `
		WITH verde AS (SELECT project_id, max(tip) AS tip FROM verify_runs WHERE project_id = ANY($1) AND ok GROUP BY project_id),
		lands AS (
			SELECT t.project_id, t.tx,
			       EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv
			FROM trunk_index t
			WHERE t.project_id = ANY($1) AND t.kind = 'land' AND t.landed_at >= $2 AND t.landed_at < $3
		)
		SELECT l.project_id, count(*),
		       count(*) FILTER (WHERE NOT l.rv AND l.tx <= coalesce(v.tip, 0)),
		       count(*) FILTER (WHERE NOT l.rv AND l.tx > coalesce(v.tip, 0)),
		       count(*) FILTER (WHERE l.rv)
		FROM lands l LEFT JOIN verde v ON v.project_id = l.project_id
		GROUP BY l.project_id`, all, from, to)
	if err != nil {
		return out, err
	}
	var id uuid.UUID
	var lands OrgPeriodCounts
	if _, err := pgx.ForEachRow(rows, []any{&id, &lands.Landed, &lands.Verified, &lands.Pending, &lands.Reverted}, func() error {
		of(id).add(lands)
		return nil
	}); err != nil {
		return out, err
	}
	if err := each(issues, `SELECT i.project_id, count(*) FROM issues i
		WHERE i.project_id = ANY($1) AND i.created_at >= $2 AND i.created_at < $3 AND `+issueOpenedHere+`
		GROUP BY i.project_id`, func(c *OrgPeriodCounts, n int) { c.IssuesOpened = n }); err != nil {
		return out, err
	}
	if err := each(issues, `SELECT i.project_id, count(*) FROM issues i
		WHERE i.project_id = ANY($1) AND i.state = 'closed' AND i.closed_at >= $2 AND i.closed_at < $3 AND `+issueNotHidden+`
		GROUP BY i.project_id`, func(c *OrgPeriodCounts, n int) { c.IssuesClosed = n }); err != nil {
		return out, err
	}
	if err := each(discussions, `SELECT project_id, count(*) FROM discussions
		WHERE project_id = ANY($1) AND NOT hidden AND created_at >= $2 AND created_at < $3
		GROUP BY project_id`, func(c *OrgPeriodCounts, n int) { c.DiscussionsOpened = n }); err != nil {
		return out, err
	}
	if err := each(discussions, `SELECT project_id, count(*) FROM discussions
		WHERE project_id = ANY($1) AND NOT hidden AND state = 'cerrada' AND closed_at >= $2 AND closed_at < $3
		GROUP BY project_id`, func(c *OrgPeriodCounts, n int) { c.DiscussionsClosed = n }); err != nil {
		return out, err
	}
	if err := each(all, `SELECT project_id, count(*) FROM releases
		WHERE project_id = ANY($1) AND state = 'published' AND published_at >= $2 AND published_at < $3
		GROUP BY project_id`, func(c *OrgPeriodCounts, n int) { c.Releases = n }); err != nil {
		return out, err
	}

	rows, err = s.pool.Query(ctx, `SELECT project_id, tag, title, published_at, prerelease FROM releases
		WHERE project_id = ANY($1) AND state = 'published' AND published_at >= $2 AND published_at < $3
		ORDER BY published_at DESC, tag LIMIT $4`, all, from, to, MaxPeriodItems)
	if err != nil {
		return out, err
	}
	var rel OrgPeriodRelease
	if _, err := pgx.ForEachRow(rows, []any{&id, &rel.Tag, &rel.Title, &rel.At, &rel.Prerelease}, func() error {
		r := rel
		r.Project, r.At = names[id], r.At.UTC()
		out.Releases = append(out.Releases, r)
		return nil
	}); err != nil {
		return out, err
	}

	for id, c := range counts {
		if c.Activity() == 0 {
			continue
		}
		out.Totals.add(*c)
		out.Projects = append(out.Projects, OrgPeriodProject{Project: names[id], Counts: *c})
	}
	slices.SortFunc(out.Projects, func(a, b OrgPeriodProject) int {
		if d := b.Counts.Activity() - a.Counts.Activity(); d != 0 {
			return d
		}
		return strings.Compare(a.Project, b.Project)
	})
	out.Active = len(out.Projects)
	out.Projects = out.Projects[:min(len(out.Projects), MaxOrgPeriodProjects)]
	return out, nil
}
