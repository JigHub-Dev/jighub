package api

// «Retomar» enseña a quien repartió un issue en tareas en qué van: un orquestador que arranca sin memoria no tiene otra
// forma de saber qué planes dejó abiertos.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/secciones"
)

// resumePlans es cuántos planes se cuentan: cada uno lee sus tareas.
const resumePlans = 10

type resumePlanJSON struct {
	Project string `json:"project"`
	Number  int    `json:"number"` // el issue padre
	Title   string `json:"title"`
	Total   int    `json:"total"`
	Done    int    `json:"done"` // con las descartadas
	Doing   int    `json:"in_progress"`
	Blocked int    `json:"blocked"`
	Failed  int    `json:"failed"`
	Pending int    `json:"pending"`
	URL     string `json:"url"`
}

// plans son los issues abiertos que abrió ese nombre y que tienen sub-issues.
func (r *resumeRun) plans(ctx context.Context, all []uuid.UUID, _ time.Time) error {
	// `autor:*` y `autor:ninguno` no son nombres.
	if r.me.name == "*" || strings.EqualFold(r.me.name, "ninguno") {
		return nil
	}
	var ps []conv.Project
	byID := map[uuid.UUID]conv.Project{}
	for _, id := range all {
		p := r.by[id]
		if secciones.Off(p.p, secciones.Issues) {
			continue
		}
		org, _, _ := strings.Cut(p.name, "/")
		cp := conv.Project{ID: p.p.ID, OrgID: p.p.OrgID, OrgSlug: org, Slug: p.p.Slug}
		ps, byID[p.p.ID] = append(ps, cp), cp
	}
	if len(ps) == 0 {
		return nil
	}
	q := issues.ParseQuery("is:open hijos:*")
	q.Author = r.me.name
	found, err := r.a.iss.Issues.SearchRows(ctx, ps, q, 0, resumePlans+1)
	if err != nil {
		return err
	}
	if len(found) > resumePlans {
		found, r.out.Truncated = found[:resumePlans], true
	}
	for _, i := range found {
		p := r.by[i.ProjectID]
		// Lo de la cola (quién la tiene, los intentos) solo cuenta para los miembros.
		member := r.a.d.Authz.Member(ctx, r.c.actor, authz.ProjectRes(p.p))
		g, err := r.a.iss.Issues.Progress(ctx, byID[i.ProjectID], i.Number, member)
		if err != nil {
			return err
		}
		r.out.Plans = append(r.out.Plans, resumePlanJSON{Project: p.name, Number: i.Number, Title: resumeLine(i.Title),
			Total: g.Total, Done: g.Done + g.Discarded, Doing: g.Doing, Blocked: g.Blocked, Failed: g.Failed, Pending: g.Pending,
			URL: p.url + "/issues/" + strconv.Itoa(i.Number)})
	}
	return nil
}
