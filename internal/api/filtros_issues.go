package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Filtros guardados de issues (docs/diseno/FILTROS-GUARDADOS.md). Todas las rutas piden leer el proyecto (projectFor); los
// compartidos, además, `project.land` para escribirlos. internal/issues decide qué filtro ve cada quien: el de otra persona no
// existe para quien pregunta.

func init() {
	base := projectGroup + "/issue-filters"
	for k, v := range map[string]opDoc{
		"GET " + base: {Tag: tIssues, Summary: "Filtros guardados", Public: true, Perm: authz.ProjectRead, List: true, Resp: issueFilterJSON{}, Query: paged(),
			Desc: "Los compartidos del proyecto y los de quien llama; sin token, solo los compartidos. `query` es la búsqueda de `GET …/issues?q=`; `yo` vale por quien la ejecuta."},
		"POST " + base: {Tag: tIssues, Summary: "Guardar un filtro", Perm: authz.ProjectRead, Body: issueFilterIn{}, Resp: issueFilterJSON{}, Status: 201,
			Desc: "`name` (1 a 60) y `query` (1 a 500, se guarda en su forma canónica). Con `shared: true` es del proyecto y pide además `project.land`. Hasta 20 compartidos y 20 propios por proyecto: pasado el tope, o con el nombre repetido, 409 `conflict`."},
		"PATCH " + base + "/{id}": {Tag: tIssues, Summary: "Cambiar un filtro", Perm: authz.ProjectRead, Body: issueFilterPatch{}, Resp: issueFilterJSON{},
			Desc: "`name`, `query` y `pinned`; lo que no va se queda. Los compartidos piden `project.land`. Cambiar `query` hace que los avisos vuelvan a contar desde ahora."},
		"DELETE " + base + "/{id}": {Tag: tIssues, Summary: "Borrar un filtro", Perm: authz.ProjectRead, NoContent: true,
			Desc: "Los compartidos piden `project.land`. Se apagan sus avisos."},
		"PUT " + base + "/{id}/alert": {Tag: tIssues, Summary: "Avisarme de lo nuevo de un filtro", Perm: authz.ProjectRead, NoContent: true,
			Desc: "Lo que ya cumple no se avisa. Hasta 10 por proyecto (409 `conflict`); con más de 500 resultados, 422 `invalid`. Es idempotente. Encendido con un token queda limitado a él (lo de otros proyectos cuenta solo si el token los lee) y se apaga si se revoca o vence."},
		"DELETE " + base + "/{id}/alert": {Tag: tIssues, Summary: "Dejar de avisarme de un filtro", Perm: authz.ProjectRead, NoContent: true},
	} {
		docs[k] = v
	}
}

func (a *API) registerIssueFilters(b string) {
	a.handle("GET "+b+"/issue-filters", a.any(a.issueFilterList))
	a.handle("POST "+b+"/issue-filters", a.need(a.issueFilterCreate))
	a.handle("PATCH "+b+"/issue-filters/{id}", a.need(a.issueFilterChange))
	a.handle("DELETE "+b+"/issue-filters/{id}", a.need(a.issueFilterDelete))
	a.handle("PUT "+b+"/issue-filters/{id}/alert", a.need(a.issueFilterAlertOn))
	a.handle("DELETE "+b+"/issue-filters/{id}/alert", a.need(a.issueFilterAlertOff))
}

type issueFilterJSON struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Query       string    `json:"query"`
	Shared      bool      `json:"shared"`
	Pinned      bool      `json:"pinned"`
	Alert       bool      `json:"alert"`                  // quien llama tiene el aviso encendido
	AlertPaused bool      `json:"alert_paused,omitempty"` // en pausa: más de 500 resultados
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type issueFilterIn struct {
	Name   string `json:"name"`
	Query  string `json:"query"`
	Shared bool   `json:"shared,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
}

type issueFilterPatch struct {
	Name   *string `json:"name,omitempty"`
	Query  *string `json:"query,omitempty"`
	Pinned *bool   `json:"pinned,omitempty"`
}

func (a *API) issueFilterView(org store.Organization, p store.Project, f issues.SavedFilter) issueFilterJSON {
	return issueFilterJSON{ID: f.ID.String(), Name: f.Name, Query: f.Search, Shared: f.Shared, Pinned: f.Pinned, Alert: f.Alert,
		AlertPaused: f.TooBroad, URL: a.base(org, p) + "/issues?" + url.Values{"q": {f.Search}}.Encode(), CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}
}

// filterCall resuelve el proyecto y quién llama. La triage sale de Can(), así que respeta el alcance del token.
func (a *API) filterCall(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, conv.Project, issues.FilterUser, bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return org, p, cp, issues.FilterUser{}, false
	}
	who := issues.FilterUser{}
	if !c.actor.IsAnonymous() {
		who = issues.FilterUser{ID: c.actor.ID, Name: c.actor.Handle, Triage: a.can(r.Context(), c, authz.ProjectLand, p), Token: c.actor.Token}
	}
	return org, p, cp, who, true
}

func (a *API) failFilter(w http.ResponseWriter, r *http.Request, c caller, p store.Project, err error) {
	switch {
	case errors.Is(err, issues.ErrFilter):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, issues.ErrFilterTriage):
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
	case errors.Is(err, issues.ErrFilterToken):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issues.ErrFilterTaken), errors.Is(err, issues.ErrFilterLimit), errors.Is(err, issues.ErrFilterAlertLimit):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrFilterName), errors.Is(err, issues.ErrFilterSearch), errors.Is(err, issues.ErrFilterBroad), errors.Is(err, issues.ErrFilterTerms):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		a.failIssue(w, err)
	}
}

func filterID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", issues.ErrFilter.Error())
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) issueFilterList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, who, good := a.filterCall(w, r, c)
	if !good {
		return
	}
	list, err := a.iss.Issues.Filters(r.Context(), cp, who)
	if err != nil {
		a.failFilter(w, r, c, p, err)
		return
	}
	out := make([]issueFilterJSON, 0, len(list))
	for _, f := range list {
		out = append(out, a.issueFilterView(org, p, f))
	}
	if pg, good := paginate(w, r, out, func(f issueFilterJSON) string { return f.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) issueFilterCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, who, good := a.filterCall(w, r, c)
	if !good {
		return
	}
	var in issueFilterIn
	if !readStrict(w, r, &in) {
		return
	}
	f, err := a.iss.Issues.CreateFilter(r.Context(), cp, who, issues.NewFilter{Name: in.Name, Search: in.Query, Shared: in.Shared, Pinned: in.Pinned})
	if err != nil {
		a.failFilter(w, r, c, p, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.issueFilterView(org, p, f))
}

func (a *API) issueFilterChange(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, who, good := a.filterCall(w, r, c)
	if !good {
		return
	}
	id, good := filterID(w, r)
	if !good {
		return
	}
	var in issueFilterPatch
	if !readStrict(w, r, &in) {
		return
	}
	f, err := a.iss.Issues.UpdateFilter(r.Context(), cp, who, id, issues.FilterChange{Name: in.Name, Search: in.Query, Pinned: in.Pinned})
	if err != nil {
		a.failFilter(w, r, c, p, err)
		return
	}
	ok(w, a.issueFilterView(org, p, f))
}

func (a *API) issueFilterDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, who, good := a.filterCall(w, r, c)
	if !good {
		return
	}
	id, good := filterID(w, r)
	if !good {
		return
	}
	if err := a.iss.Issues.DeleteFilter(r.Context(), cp, who, c.actor, id); err != nil {
		a.failFilter(w, r, c, p, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) issueFilterAlertOn(w http.ResponseWriter, r *http.Request, c caller) {
	a.issueFilterAlert(w, r, c, true)
}
func (a *API) issueFilterAlertOff(w http.ResponseWriter, r *http.Request, c caller) {
	a.issueFilterAlert(w, r, c, false)
}

func (a *API) issueFilterAlert(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	_, p, cp, who, good := a.filterCall(w, r, c)
	if !good {
		return
	}
	id, good := filterID(w, r)
	if !good {
		return
	}
	if err := a.iss.Issues.SetFilterAlert(r.Context(), cp, who, id, on); err != nil {
		a.failFilter(w, r, c, p, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
