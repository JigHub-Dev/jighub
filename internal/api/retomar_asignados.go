package api

// «Retomar» enseña también lo abierto que alguien le asignó y no tomó de la cola: sin esto un encargo hecho a mano se pierde
// cuando el agente arranca sin memoria.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/secciones"
)

type resumeAssignedJSON struct {
	Project string `json:"project"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Blocked bool   `json:"blocked,omitempty"` // lo bloquea otro issue abierto
	URL     string `json:"url"`
}

// assigned va detrás de queue: lo tomado de la cola ya salió allí.
func (r *resumeRun) assigned(ctx context.Context, all []uuid.UUID, _ time.Time) error {
	// `asignado:*` y `asignado:ninguno` no son nombres.
	if r.me.name == "*" || strings.EqualFold(r.me.name, "ninguno") {
		return nil
	}
	var ps []conv.Project
	for _, id := range all {
		p := r.by[id]
		if secciones.Off(p.p, secciones.Issues) {
			continue
		}
		org, _, _ := strings.Cut(p.name, "/")
		ps = append(ps, conv.Project{ID: p.p.ID, OrgID: p.p.OrgID, OrgSlug: org, Slug: p.p.Slug})
	}
	if len(ps) == 0 {
		return nil
	}
	q := issues.ParseQuery("is:open")
	q.Assignee = r.me.name
	found, err := r.a.iss.Issues.SearchRows(ctx, ps, q, 0, resumeRows)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, x := range r.out.Queue {
		taken[x.Project+"#"+strconv.Itoa(x.Number)] = true
	}
	for _, i := range found {
		p := r.by[i.ProjectID]
		n := strconv.Itoa(i.Number)
		if taken[p.name+"#"+n] {
			continue
		}
		r.out.Assigned = append(r.out.Assigned, resumeAssignedJSON{Project: p.name, Number: i.Number, Title: resumeLine(i.Title),
			Blocked: i.OpenBlockers > 0, URL: p.url + "/issues/" + n})
	}
	return nil
}
