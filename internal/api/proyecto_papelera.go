package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// La papelera de un proyecto: etiquetas, hitos, filtros, reglas, repeticiones, plantillas y categorías que quitó un agente.
// (GET /trash es otra cosa: el texto de conversación eliminado, DECISIONES D25.) Cada tipo se ve y se restaura con el mismo
// permiso que pide borrarlo; eliminar para siempre, además, es de personas.

type removedJSON struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	RemovedBy string    `json:"removed_by"`
	RemovedAt time.Time `json:"removed_at"`
}

type removedOut struct {
	Data []removedJSON `json:"data"`
	// Truncated: se llegó al tope (las 500 más recientes) y puede haber anteriores.
	Truncated bool `json:"truncated,omitempty"`
}

func toRemoved(e papelera.Entry) removedJSON {
	return removedJSON{ID: e.ID.String(), Kind: string(e.Kind), Name: e.Name, RemovedBy: e.By, RemovedAt: e.At}
}

// removedPerm es lo que pide cada tipo y la acción de auditoría con que se anota su vuelta.
var removedPerm = map[papelera.Kind]struct {
	perm   authz.Action
	audit  string
	entity string
}{
	papelera.Label:              {authz.ProjectSettings, audit.LabelChanged, "label"},
	papelera.Milestone:          {authz.ProjectLand, audit.MilestoneChanged, "milestone"},
	papelera.IssueFilter:        {authz.ProjectLand, "", "issue_filter"},
	papelera.AutomationRule:     {authz.ProjectSettings, audit.AutomationUpdated, "automation_rule"},
	papelera.RecurringIssue:     {authz.ProjectSettings, audit.AutomationUpdated, "recurring_issue"},
	papelera.ReplyTemplate:      {authz.ProjectSettings, audit.ReplyTemplateChanged, "reply_template"},
	papelera.DiscussionCategory: {authz.ProjectSettings, "project.discussion.category", "discussion_category"},
	papelera.AnalysisReport:     {authz.ProjectSettings, audit.AnalysisReportRestored, "analysis_report"},
	papelera.ReleaseAttachment:  {authz.ProjectLand, "release.restored", "release"},
	papelera.ReleaseDraft:       {authz.ProjectLand, "release.restored", "release"},
	papelera.PackageVersion:     {authz.PackagePublish, "package.restored", "package"},
}

func (a *API) removedProjectRoutes() {
	const p = "/api/v1/projects/{org}/{project}/removed"
	a.handle("GET "+p, a.need(a.projectRemoved))
	a.handle("POST "+p+"/{id}/restore", a.need(a.projectRemovedRestore))
	a.handle("DELETE "+p+"/{id}", a.need(a.projectRemovedPurge))
}

// mayRemoved dice si c puede lo de una entrada. Un filtro propio es de su dueño y de nadie más; los compartidos, de quien
// hace triaje. known es false para lo que quien pide ni siquiera ve.
func (a *API) mayRemoved(r *http.Request, c caller, p store.Project, e papelera.Entry) (may, known bool) {
	if e.Owner != uuid.Nil {
		mine := e.Owner == c.actor.ID && a.can(r.Context(), c, authz.ProjectRead, p)
		return mine, mine
	}
	k, found := removedPerm[e.Kind]
	if e.Kind == papelera.PackageVersion { // lo mismo que retirar: además de publicar, mantener el proyecto
		return a.pkg.MayRetract != nil && a.pkg.MayRetract(r.Context(), c.actor, p) == nil, true
	}
	return found && a.can(r.Context(), c, k.perm, p), found
}

func (a *API) projectRemoved(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	list, err := a.iss.Issues.Removed(r.Context(), p)
	if err != nil {
		a.failProjectRemoved(w, err)
		return
	}
	out := removedOut{Data: make([]removedJSON, 0, len(list)), Truncated: len(list) >= papelera.MaxList}
	may := map[authz.Action]bool{}
	for _, e := range list {
		if e.Owner == uuid.Nil {
			// Una vez por permiso, no por entrada.
			perm := removedPerm[e.Kind].perm
			allowed, seen := may[perm]
			if !seen {
				allowed, _ = a.mayRemoved(r, c, p, e)
				may[perm] = allowed
			}
			if allowed {
				out.Data = append(out.Data, toRemoved(e))
			}
		} else if allowed, _ := a.mayRemoved(r, c, p, e); allowed {
			out.Data = append(out.Data, toRemoved(e))
		}
	}
	ok(w, out)
}

// projectRemovedEntry resuelve el proyecto y la entrada de la ruta, con el permiso de su tipo.
func (a *API) projectRemovedEntry(w http.ResponseWriter, r *http.Request, c caller) (store.Project, papelera.Entry, bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return p, papelera.Entry{}, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failProjectRemoved(w, papelera.ErrNotFound)
		return p, papelera.Entry{}, false
	}
	e, err := a.iss.Issues.RemovedEntry(r.Context(), p, id)
	if err != nil {
		a.failProjectRemoved(w, err)
		return p, e, false
	}
	may, known := a.mayRemoved(r, c, p, e)
	switch {
	case may:
		return p, e, true
	case !known:
		a.failProjectRemoved(w, papelera.ErrNotFound)
	default:
		a.deny(w, r, c, removedPerm[e.Kind].perm, "project", p.ID.String())
	}
	return p, e, false
}

func (a *API) projectRemovedRestore(w http.ResponseWriter, r *http.Request, c caller) {
	p, e, good := a.projectRemovedEntry(w, r, c)
	if !good {
		return
	}
	var err error
	if e.Kind == papelera.PackageVersion {
		err = a.pkg.Pkgs.Restore(r.Context(), p, e.ID)
	} else if e.Kind == papelera.AnalysisReport {
		err = a.t.Analysis.RestoreReport(r.Context(), p, e.ID, c.actor)
	} else if e.Kind == papelera.ReleaseAttachment || e.Kind == papelera.ReleaseDraft {
		var who trunks.Actor
		if who, err = a.trunkActor(r.Context(), c); err == nil {
			err = a.rel.Rels.RestoreRemoved(r.Context(), p, who, e.ID)
		}
		if releases.IsForbidden(err) {
			a.failRel(w, err)
			return
		}
	} else {
		_, err = a.iss.Issues.RestoreRemoved(r.Context(), p, e.ID)
	}
	if err != nil {
		a.failProjectRemoved(w, err)
		return
	}
	if k := removedPerm[e.Kind]; k.audit != "" {
		a.auditProject(r, c, p, k.audit, k.entity, e.Name)
	}
	ok(w, toRemoved(e))
}

func (a *API) projectRemovedPurge(w http.ResponseWriter, r *http.Request, c caller) {
	p, e, good := a.projectRemovedEntry(w, r, c)
	if !good {
		return
	}
	var err error
	if e.Kind == papelera.PackageVersion {
		err = a.pkg.Pkgs.Purge(r.Context(), p, e.ID, c.actor)
	} else if e.Kind == papelera.ReleaseAttachment || e.Kind == papelera.ReleaseDraft {
		err = a.rel.Rels.PurgeRemoved(r.Context(), p, c.actor, e.ID)
	} else {
		err = a.iss.Issues.PurgeRemoved(r.Context(), p, c.actor, e.ID)
	}
	if err != nil {
		a.failProjectRemoved(w, err)
		return
	}
	if k := removedPerm[e.Kind]; k.audit != "" {
		a.auditProject(r, c, p, k.audit, k.entity, e.Name)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) failProjectRemoved(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, papelera.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, papelera.ErrPeople):
		fail(w, http.StatusForbidden, "people_only", err.Error())
	case errors.Is(err, papelera.ErrTaken), errors.Is(err, papelera.ErrGone):
		failConflict(w, "conflict", err)
	case errors.Is(err, analysis.ErrLimit):
		failConflict(w, "limit", err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func init() {
	p := projectGroup + "/removed"
	docs["GET "+p] = opDoc{Tag: tIssues, Summary: "Papelera del proyecto", Perm: authz.ProjectRead, Resp: removedOut{},
		Desc: "Lo que los agentes quitaron: etiquetas, hitos, filtros, reglas, repeticiones, plantillas de respuesta, categorías de discusión, informes de análisis, adjuntos y borradores de versión y versiones de paquetes (`package.publish` y mantener; mientras están aquí se siguen bajando). Solo salen los tipos que puedes borrar (`project.settings`; hitos y filtros compartidos, `project.land`; un filtro propio, su dueño)."}
	docs["POST "+p+"/{id}/restore"] = opDoc{Tag: tIssues, Summary: "Restaurar algo de la papelera del proyecto", Perm: authz.ProjectRead, Resp: removedJSON{},
		Desc: "Con el permiso de su tipo. Vuelve con sus identificadores: la etiqueta a donde estaba puesta, el hito a sus issues. 409 si ya hay otro con ese nombre."}
	docs["DELETE "+p+"/{id}"] = opDoc{Tag: tIssues, Summary: "Eliminar para siempre algo de la papelera del proyecto", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Solo una persona con el permiso de su tipo: a un agente responde 403 `people_only`."}
}
