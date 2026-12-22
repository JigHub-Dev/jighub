package api

// Proyectos parecidos a uno, por temas: los mismos que su portada.

import "net/http"

type similarJSON struct {
	Org          string `json:"org"`
	Project      string `json:"project"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	SharedTopics int    `json:"shared_topics"`
	URL          string `json:"url"`
}

func (a *API) registerSimilar() {
	a.handle("GET /api/v1/projects/{org}/{project}/similar", a.any(a.similarProjects))
}

func (a *API) similarProjects(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	found, err := com.Similar(r.Context(), p.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]similarJSON, 0, len(found))
	for _, x := range found {
		out = append(out, similarJSON{Org: x.OrgSlug, Project: x.ProjectSlug, Name: x.Name, Description: x.Description, SharedTopics: x.Shared,
			URL: a.webURL("/" + x.OrgSlug + "/" + x.ProjectSlug)})
	}
	if page, good := paginate(w, r, out, func(s similarJSON) string { return s.Org + "/" + s.Project }, seqKey); good {
		ok(w, page)
	}
}
