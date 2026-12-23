package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Convertir una casilla de la descripción en sub-issue (docs/diseno/CASILLA-A-SUB-ISSUE.md).
//
//	POST .../issues/{n}/tasks/{task}/sub-issue  {"text_version": "…"}
//
// `task` es el número de la casilla (desde 1, en orden de aparición) en el texto que se leyó, que `text_version` fija. Pide
// poder reescribir esa descripción y abrir issues; abre como `POST /issues`, con su cupo y sus avisos.

type taskConvertIn struct {
	TextVersion string `json:"text_version"` // la del detalle del issue
}

func (a *API) issueTaskConvert(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	task, err := strconv.Atoi(r.PathValue("task"))
	if err != nil || task < 1 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa casilla.")
		return
	}
	var in taskConvertIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.TextVersion == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Falta text_version, la del detalle del issue.")
		return
	}
	ctx, actor := r.Context(), c.convActor()
	cur, err := a.iss.Issues.Load(ctx, cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	triage := a.can(ctx, c, authz.ProjectLand, p)
	if !triage && (cur.AuthorID == nil || *cur.AuthorID != c.actor.ID) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	rights, err := a.iss.Issues.RightsOf(ctx, cp, cur, actor, triage)
	if err == nil {
		err = rights.Rewrite
	}
	if err != nil {
		a.failIssue(w, err)
		return
	}
	if !triage && !a.catalog(ctx, c, p).BlankEnabled {
		fail(w, http.StatusUnprocessableEntity, "template_required", "Este proyecto exige una plantilla para abrir issues: sin triaje no se abre desde una casilla.")
		return
	}
	d, err := a.iss.Conv.Description(ctx, issues.Subject(cp, n))
	if err != nil {
		failPage(w, err)
		return
	}
	if textVersion(cur.Title, d.Raw) != in.TextVersion {
		failTextChanged(w)
		return
	}
	if triage {
		ctx = conv.WithModerator(ctx) // como al editar: escribe también en lo bloqueado
	}
	child, err := a.iss.Issues.ConvertTask(ctx, cp, n, actor, task, d.Rev, triage)
	if err != nil && child.Number == 0 {
		a.failIssue(w, err)
		return
	}
	full, err := a.iss.Issues.Load(ctx, cp, child.Number)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(issueView(a.base(store.Organization{Slug: org.Slug}, p), full))
}
