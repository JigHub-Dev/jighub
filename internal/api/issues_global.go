package api

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// GET /api/v1/issues?q=: la búsqueda de issues entre todos los proyectos que el token (o la sesión) puede leer. Misma sintaxis que
// la de un proyecto, más `proyecto:<slug>` y `org:<slug>`; `yo` vale por quien llama. Sin token lee solo lo público. Cada issue
// trae `org` y `project`.

// maxIssueSkip es el puesto más alto que admite un cursor de issues: el OFFSET de la base es de 32 bits.
const maxIssueSkip = 1<<31 - 1 - maxLimit - 1

// issueCursor lee limit y cursor de una lista de issues. El orden lo da la búsqueda (`orden:`), así que el cursor es el puesto
// por el que se sigue y la base entrega solo esa página.
func issueCursor(w http.ResponseWriter, r *http.Request) (limit, skip int, good bool) {
	limit, cursor, good := params(w, r)
	if !good || cursor == "" {
		return limit, 0, good
	}
	n, err := strconv.Atoi(strings.TrimPrefix(cursor, "o:"))
	if !strings.HasPrefix(cursor, "o:") || err != nil || n < 1 || n > maxIssueSkip {
		fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
		return 0, 0, false
	}
	return limit, n, true
}

// issuePage arma la página de lo leído (el de más dice si sigue) y anuncia en X-Total-Count cuántos cumplen la búsqueda.
func issuePage[T any](w http.ResponseWriter, r *http.Request, items []T, limit, skip, total int) Page[T] {
	if total >= 0 {
		w.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	pg := Page[T]{Data: append([]T{}, items[:min(limit, len(items))]...)}
	if len(items) > limit {
		next := encodeCursor("o:" + strconv.Itoa(skip+limit))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	return pg
}

// globalIssueJSON es un issue de la búsqueda entre proyectos: el de siempre más el proyecto al que pertenece.
type globalIssueJSON struct {
	issueJSON
	Org     string `json:"org"`
	Project string `json:"project"`
}

func (a *API) issueSearch(w http.ResponseWriter, r *http.Request, c caller) {
	visible, err := a.d.Authz.VisibleProjects(r.Context(), c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	type where struct {
		org store.Organization
		p   store.Project
	}
	orgs := map[string]store.Organization{}
	byID := map[string]where{}
	cps := make([]conv.Project, 0, len(visible))
	for _, p := range visible {
		org, found := orgs[p.OrgID.String()]
		if !found {
			if org, err = a.d.Q.GetOrg(r.Context(), p.OrgID); err != nil {
				continue
			}
			orgs[p.OrgID.String()] = org
		}
		byID[p.ID.String()] = where{org, p}
		cps = append(cps, conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug})
	}
	qs := r.URL.Query().Get("q")
	if !r.URL.Query().Has("q") {
		qs = "is:open"
	}
	q := issues.ParseQuery(qs)
	if q.TooBig {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", issues.ErrFilterTerms.Error())
		return
	}
	if q.UsesMe() && c.actor.IsAnonymous() {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "«yo» necesita una cuenta o un token.")
		return
	}
	limit, skip, good := issueCursor(w, r)
	if !good {
		return
	}
	found, total, err := a.iss.Issues.SearchPage(r.Context(), cps, q.Resolve(c.actor.Handle), skip, limit+1)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := make([]globalIssueJSON, 0, len(found))
	for _, i := range found {
		x := byID[i.ProjectID.String()]
		out = append(out, globalIssueJSON{issueJSON: issueView(a.base(x.org, x.p), i), Org: x.org.Slug, Project: x.p.Slug})
	}
	ok(w, issuePage(w, r, out, limit, skip, total))
}
