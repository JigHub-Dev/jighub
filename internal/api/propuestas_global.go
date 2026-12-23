package api

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// GET /api/v1/proposals: las propuestas de todos los proyectos que el token puede leer, como `/propuestas` en la web. `ver` es
// `pedidas` (te pidieron revisarlas), `revisar` (abiertas de otros donde puedes unir), `mias` (tuyas y de tus agentes) o
// `todas`. Sin token solo vale `todas`, y lee lo público.

type globalPropJSON struct {
	propJSON
	Org     string `json:"org"`
	Project string `json:"project"`
}

func (a *API) propSearch(w http.ResponseWriter, r *http.Request, c caller) {
	ver := r.URL.Query().Get("ver")
	if ver == "" {
		ver = "todas"
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		state = proposals.StateOpen
	}
	switch ver {
	case "pedidas", "revisar", "mias", "todas":
	default:
		failDetails(w, http.StatusUnprocessableEntity, "invalid_query", "`ver` es pedidas, revisar, mias o todas.", campoerr.Dato{Field: "ver", Allowed: []string{"pedidas", "revisar", "mias", "todas"}})
		return
	}
	switch state {
	case proposals.StateOpen, proposals.StateMerged, proposals.StateClosed:
	default:
		failDetails(w, http.StatusUnprocessableEntity, "invalid_query", "`state` es open, merged o closed.", campoerr.Dato{Field: "state", Allowed: []string{"open", "merged", "closed"}})
		return
	}
	if ver != "todas" && c.actor.IsAnonymous() {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "`ver="+ver+"` necesita un token.")
		return
	}
	limit, skip, good := issueCursor(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	type where struct {
		org store.Organization
		p   store.Project
	}
	orgs := map[uuid.UUID]store.Organization{}
	byID := map[uuid.UUID]where{}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, p := range visible {
		org, found := orgs[p.OrgID]
		if !found {
			if org, err = a.d.Q.GetOrg(ctx, p.OrgID); err != nil {
				continue
			}
			orgs[p.OrgID] = org
		}
		byID[p.ID] = where{org, p}
		ids = append(ids, p.ID)
	}
	if ver == "revisar" {
		pending, err := a.prop.Props.AwaitingReview(ctx, ids, c.actor.ID)
		if err != nil {
			a.failProp(w, err)
			return
		}
		ids = ids[:0]
		for _, id := range pending {
			x, ok := byID[id]
			if ok && !x.p.ArchivedAt.Valid && a.d.Authz.Can(ctx, c.actor, authz.ProjectLand, authz.ProjectRes(x.p)) {
				ids = append(ids, id)
			}
		}
	}
	f := proposals.AcrossFilter{Projects: ids, State: state, Me: c.actor.ID, Mine: ver == "mias", ToReview: ver == "revisar",
		Asked: ver == "pedidas", Limit: limit + 1, Skip: skip}
	items, total, err := a.prop.Props.Across(ctx, f)
	if err != nil {
		a.failProp(w, err)
		return
	}
	waiting, err := a.prop.Props.AutoMergesAcross(ctx, items)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := make([]globalPropJSON, 0, len(items))
	for _, it := range items {
		x := byID[it.Project]
		it.PendingApproval = "" // es de la ficha, para miembros: la lista entre proyectos no lo dice
		j := a.propView(a.projectBase(x.org.Slug, x.p.Slug), it.Proposal)
		j.AutoMergePending = waiting[it.ID]
		out = append(out, globalPropJSON{propJSON: j, Org: x.org.Slug, Project: x.p.Slug})
	}
	byProject := map[uuid.UUID][]proposals.Proposal{}
	views := map[uuid.UUID]*propJSON{}
	for i, it := range items {
		byProject[it.Project] = append(byProject[it.Project], it.Proposal)
		views[it.ID] = &out[i].propJSON
	}
	for id, list := range byProject {
		a.propMarks(ctx, byID[id].p, list, views)
	}
	// Una página pasada del final no sabe cuántas hay.
	if len(items) == 0 && skip > 0 {
		total = -1
	}
	ok(w, issuePage(w, r, out, limit, skip, total))
}
