package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Relaciones con issues de otros proyectos de la misma organización (docs/ISSUES.md, «Relaciones entre proyectos»).
//
//	GET    .../issues/{n}/project-relations      las que quien llama puede ver: [{relation, project, number, title, state}]
//	POST   .../issues/{n}/project-relations      {"relation": "blocked_by"|"blocks"|"parent"|"sub_issue", "project": "<slug>", "number": N}
//	DELETE .../issues/{n}/project-relations/{relation}/{target}/{other}
//
// Las dos que escriben piden project.land en los dos proyectos con el token usado; un proyecto que no se puede leer responde
// 404 como si no existiera. El detalle del issue trae las mismas en `project_relations`, y `blocked` cuenta las que se ven.

type projectRelationJSON struct {
	Relation string `json:"relation"` // blocked_by | blocks | parent | sub_issue
	Project  string `json:"project"`  // slug, en la misma organización
	refJSON
}

type projectRelationsJSON struct {
	Relations []projectRelationJSON `json:"project_relations"`
}

type projectRelationIn struct {
	Relation string `json:"relation"` // blocked_by (el otro bloquea a este), blocks, parent (el otro es su padre) o sub_issue
	Project  string `json:"project"`  // slug de otro proyecto de la misma organización
	Number   int    `json:"number"`   // número del issue en ese proyecto
}

func crossView(l issues.CrossList) []projectRelationJSON {
	out := make([]projectRelationJSON, 0, len(l))
	for _, r := range l {
		out = append(out, projectRelationJSON{Relation: r.Rel, Project: r.Project,
			refJSON: refJSON{Number: r.Number, Title: r.Title, HiddenText: hiddenLines(r.Title), State: r.State, StateReason: r.CloseReason}})
	}
	return out
}

// previousParentJSON es un padre de otro proyecto que el issue tuvo: sustituido por otro o quitado a mano (`removed`).
type previousParentJSON struct {
	Project    string    `json:"project"`
	ReplacedBy string    `json:"replaced_by"`
	ReplacedAt time.Time `json:"replaced_at"`
	Removed    bool      `json:"removed,omitempty"`
	refJSON
}

// previousBlockerJSON es un issue de otro proyecto que bloqueaba a este hasta que alguien quitó el bloqueo.
type previousBlockerJSON struct {
	Project   string    `json:"project"`
	RemovedBy string    `json:"removed_by"`
	RemovedAt time.Time `json:"removed_at"`
	refJSON
}

// crossInto completa la ficha: las relaciones con otros proyectos que quien llama ve, y `blocked` si alguna de ellas lo frena.
func (a *API) crossInto(ctx context.Context, cp conv.Project, n int, j *issueJSON) error {
	l, err := a.iss.Issues.Cross(ctx, cp, n)
	if err != nil {
		return err
	}
	view := crossView(l)
	j.ProjectRelations = &view
	// Sin ninguno que se pueda leer el campo no sale: igual que si nunca hubiera habido.
	before, err := a.iss.Issues.DroppedRelations(ctx, cp, n)
	if err != nil {
		return err
	}
	for _, r := range before {
		other := refJSON{Number: r.Number, Title: r.Title, HiddenText: hiddenLines(r.Title), State: r.State, StateReason: r.CloseReason}
		if r.Block {
			j.PreviousBlockers = append(j.PreviousBlockers, previousBlockerJSON{Project: r.Project, RemovedBy: r.Actor, RemovedAt: r.At, refJSON: other})
			continue
		}
		j.PreviousParents = append(j.PreviousParents, previousParentJSON{Project: r.Project, ReplacedBy: r.Actor, ReplacedAt: r.At,
			Removed: r.Removed, refJSON: other})
	}
	j.Blocked = j.Blocked || (j.State == "open" && l.OpenBlockers() > 0)
	return nil
}

func (a *API) projectRelationList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	a.writeCross(w, r.Context(), cp, n)
}

func (a *API) writeCross(w http.ResponseWriter, ctx context.Context, cp conv.Project, n int) {
	l, err := a.iss.Issues.Cross(ctx, cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	ok(w, projectRelationsJSON{Relations: crossView(l)})
}

// crossTarget resuelve los dos extremos de una escritura y exige project.land en ambos con el acceso usado.
func (a *API) crossTarget(w http.ResponseWriter, r *http.Request, c caller, slug string) (cp, other conv.Project, n int, good bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return cp, other, 0, false
	}
	if n, good = a.issueNumber(w, r); !good {
		return cp, other, 0, false
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return cp, other, 0, false
	}
	if slug == "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `project`: el proyecto del otro issue.",
			campoerr.Dato{Field: "project", Expected: "el slug de otro proyecto de la organización"})
		return cp, other, 0, false
	}
	dest, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slugInOrg(org.Slug, slug)})
	if sinLeer(w, r, err) {
		return cp, other, 0, false
	}
	if err != nil || !a.can(ctx, c, authz.ProjectRead, dest) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto en la organización o no tienes acceso.")
		return cp, other, 0, false
	}
	if !a.can(ctx, c, authz.ProjectLand, dest) {
		a.deny(w, r, c, authz.ProjectLand, "project", dest.ID.String())
		return cp, other, 0, false
	}
	if a.com.Com != nil {
		u, err := a.d.Q.GetUser(ctx, c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return cp, other, 0, false
		}
		// Una cuenta bloqueada en cualquiera de los dos no los relaciona, tampoco con un rol.
		if a.blockedIn(w, r, c, p, u) || a.blockedIn(w, r, c, dest, u) {
			return cp, other, 0, false
		}
	}
	return cp, conv.Project{ID: dest.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: dest.Slug}, n, true
}

func (a *API) projectRelationAdd(w http.ResponseWriter, r *http.Request, c caller) {
	var in projectRelationIn
	if !readJSON(w, r, &in) {
		return
	}
	cp, other, n, good := a.crossTarget(w, r, c, in.Project)
	if !good {
		return
	}
	if err := a.iss.Issues.Relate(r.Context(), cp, n, c.convActor(), in.Relation, other, in.Number); err != nil {
		a.failIssue(w, err)
		return
	}
	a.writeCross(w, r.Context(), cp, n)
}

func (a *API) projectRelationRemove(w http.ResponseWriter, r *http.Request, c caller) {
	cp, other, n, good := a.crossTarget(w, r, c, r.PathValue("target"))
	if !good {
		return
	}
	on, err := strconv.Atoi(r.PathValue("other"))
	if err != nil || on <= 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese issue.")
		return
	}
	if err := a.iss.Issues.Unrelate(r.Context(), cp, n, c.convActor(), r.PathValue("relation"), other, on); err != nil {
		a.failIssue(w, err)
		return
	}
	a.writeCross(w, r.Context(), cp, n)
}
