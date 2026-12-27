package api

// Hitos de organización (docs/diseno/HITOS-DE-ORGANIZACION.md): los de sus proyectos juntos por título, y crear, cambiar,
// cerrar o reabrir el mismo en varios a la vez. Leer, los proyectos que quien llama puede leer (sin token, los públicos);
// escribir, project.land en cada uno, como en la ruta de un solo proyecto.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/roadmap"
	"jighub/internal/store"
)

type orgMilestoneIn struct {
	Action      string  `json:"action"` // create | edit | close | reopen
	Title       string  `json:"title"`
	NewTitle    *string `json:"new_title,omitempty"`
	Description *string `json:"description,omitempty"`
	DueOn       *string `json:"due_on,omitempty"` // AAAA-MM-DD; "" la quita
	// Projects son los nombres cortos; vacío (menos al crear) son todos los que tienen ese hito y puedes cambiar.
	Projects []string `json:"projects,omitempty"`
	// DryRun dice en cuáles cambiaría y en cuáles fallaría, sin escribir nada.
	DryRun bool `json:"dry_run,omitempty"`
}

func (a *API) registerOrgMilestones() {
	a.handle("GET /api/v1/orgs/{org}/milestones", a.any(a.orgMilestoneList))
	a.handle("POST /api/v1/orgs/{org}/milestones", a.need(a.orgMilestoneApply))
}

// orgOpenProjects son los proyectos de la organización que quien llama puede leer y siguen en marcha. Responde 404 si la
// organización no existe o no hay nada en ella que pueda ver.
func (a *API) orgOpenProjects(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, []roadmap.Ref, bool) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return org, nil, false
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, nil, false
	}
	visible, err := a.visibleInOrg(ctx, c.actor, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return org, nil, false
	}
	var refs []roadmap.Ref
	for _, p := range visible {
		if p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil {
			continue
		}
		refs = append(refs, roadmap.Ref{Org: org.Slug, Project: p, Base: a.base(org, p)})
	}
	if len(refs) == 0 && !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, nil, false
	}
	slices.SortFunc(refs, func(x, y roadmap.Ref) int { return strings.Compare(x.Project.Slug, y.Project.Slug) })
	return org, refs, true
}

// visibleInOrg son los proyectos de la organización que actor ve, sin leer los del resto de la instalación.
func (a *API) visibleInOrg(ctx context.Context, actor authz.Actor, org uuid.UUID) ([]store.Project, error) {
	all, err := a.d.Q.ListProjects(ctx, org)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(all))
	for i, p := range all {
		ids[i] = p.ID
	}
	return a.d.Authz.VisibleAmong(ctx, actor, ids)
}

func (a *API) orgMilestoneList(w http.ResponseWriter, r *http.Request, c caller) {
	state := r.URL.Query().Get("state")
	switch state {
	case "":
		state = "open"
	case "all":
		state = ""
	case "open", "closed":
	default:
		failDetails(w, http.StatusBadRequest, "invalid_request", "state debe ser open, closed o all.",
			campoerr.Dato{Field: "state", Allowed: []string{"open", "closed", "all"}})
		return
	}
	_, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	var src roadmap.MilestoneLister
	if a.iss.Issues != nil {
		src = a.iss.Issues
	}
	list, err := roadmap.OrgMilestones(r.Context(), src, refs, state, time.Now())
	if err != nil {
		a.failIssue(w, err)
		return
	}
	ok(w, list)
}

func (a *API) orgMilestoneApply(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	var in orgMilestoneIn
	if !readStrict(w, r, &in) {
		return
	}
	change := roadmap.OrgMilestoneChange{Action: in.Action, Title: in.Title, NewTitle: in.NewTitle, Description: in.Description, DueOn: in.DueOn}
	if err := change.Check(len(in.Projects)); err != nil {
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
		return
	}
	if len(in.Projects) > roadmap.MaxProjects {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Son demasiados proyectos de una vez: el tope es 60.",
			campoerr.Dato{Field: "projects", Max: roadmap.MaxProjects})
		return
	}
	writable := map[string]roadmap.Ref{}
	for _, ref := range refs {
		if a.can(ctx, c, authz.ProjectLand, ref.Project) {
			writable[ref.Project.Slug] = ref
		}
	}
	if len(writable) == 0 {
		a.deny(w, r, c, authz.ProjectLand, "org", org.Slug)
		return
	}
	out := roadmap.NewMilestoneOutcome()
	targets, named := milestoneTargets(refs, writable, in.Projects, &out)
	if !named {
		if err := a.milestoneOutOfReach(ctx, refs, writable, in.Title, &out); err != nil {
			a.failIssue(w, err)
			return
		}
	}
	var editor roadmap.MilestoneEditor = a.iss.Issues
	if in.DryRun {
		editor = roadmap.Rehearsal{MilestoneLister: a.iss.Issues}
	}
	out.DryRun = in.DryRun
	roadmap.ApplyMilestone(ctx, editor, targets, c.convActor(), change, named, &out)
	action := audit.MilestoneChanged
	if change.Action == roadmap.MilestoneCreate {
		action = audit.MilestoneCreated
	}
	for i, d := range out.Done {
		if d.ID != uuid.Nil { // en un simulacro de crear todavía no hay hito
			out.Done[i].URL = a.projectBase(org.Slug, d.Project) + "/hitos/" + d.ID.String()
		}
		if !in.DryRun {
			a.auditProject(r, c, writable[d.Project].Project, action, "milestone", d.ID.String())
		}
	}
	ok(w, out)
}

// milestoneTargets resuelve los proyectos nombrados (o, sin nombres, todos los que se pueden cambiar). Uno que no se puede
// leer se contesta como uno que no existe.
func milestoneTargets(refs []roadmap.Ref, writable map[string]roadmap.Ref, names []string, out *roadmap.MilestoneOutcome) ([]roadmap.Ref, bool) {
	var targets []roadmap.Ref
	if len(names) == 0 {
		for _, ref := range refs {
			if _, can := writable[ref.Project.Slug]; can {
				targets = append(targets, ref)
			}
		}
		return targets, false
	}
	seen := map[string]bool{}
	for _, name := range names {
		slug := strings.ToLower(strings.TrimSpace(name))
		if seen[slug] {
			continue
		}
		seen[slug] = true
		if ref, can := writable[slug]; can {
			targets = append(targets, ref)
			continue
		}
		if slices.ContainsFunc(refs, func(x roadmap.Ref) bool { return x.Project.Slug == slug }) {
			out.Fail(slug, "forbidden", authz.DeniedText(authz.ProjectLand, false))
		} else {
			out.Fail(slug, "not_found", "No existe ese proyecto o no tienes acceso.")
		}
	}
	return targets, true
}

// milestoneOutOfReach dice en qué proyectos hay un hito con ese título que se queda como está porque quien pide no puede.
func (a *API) milestoneOutOfReach(ctx context.Context, refs []roadmap.Ref, writable map[string]roadmap.Ref, title string, out *roadmap.MilestoneOutcome) error {
	var rest []roadmap.Ref
	for _, ref := range refs {
		if _, can := writable[ref.Project.Slug]; !can {
			rest = append(rest, ref)
		}
	}
	list, err := roadmap.OrgMilestones(ctx, a.iss.Issues, rest, "", time.Now())
	if err != nil {
		return err
	}
	for _, m := range list.Milestones {
		if strings.EqualFold(m.Title, strings.TrimSpace(title)) {
			for _, x := range m.Projects {
				out.Fail(x.Project, "forbidden", authz.DeniedText(authz.ProjectLand, false))
			}
		}
	}
	return nil
}

func init() {
	docs["GET /api/v1/orgs/{org}/milestones"] = opDoc{Tag: tOrgs, Summary: "Hitos de la organización", Public: true, Perm: authz.ProjectRead, Resp: roadmap.OrgMilestoneList{},
		Query: []Param{{Name: "state", In: "query", Type: "string", Desc: "`open` (por omisión), `closed` o `all`."}},
		Desc:  "Los hitos de los proyectos que quien llama puede leer (sin token, los públicos), juntos por título, con el avance sumado y el de cada proyecto. Está abierto si lo está en alguno; `due_differs` dice que no todos tienen la misma fecha. Hasta 60 proyectos sin archivar; si hay más, `truncated`."}
	docs["POST /api/v1/orgs/{org}/milestones"] = opDoc{Tag: tOrgs, Summary: "Crear o cambiar un hito en varios proyectos", Perm: authz.ProjectLand,
		Body: orgMilestoneIn{}, Resp: roadmap.MilestoneOutcome{},
		Desc: "`action`: `create` (en los de `projects`), `edit` (`new_title`, `description`, `due_on`), `close` o `reopen`; salvo al crear, sin `projects` son todos los que tienen un hito con ese `title` y puedes cambiar. Pide `project.land` en cada proyecto. Responde `done`, `unchanged` (ya estaba así) y `failed` (con el motivo): lo que falla en uno no para a los demás. Cerrar deja las issues en su hito. Con `dry_run` hace las mismas comprobaciones y no escribe nada: `done` son los que cambiarían (al crear, sin `id`). No mira los topes de escritura."}
}
