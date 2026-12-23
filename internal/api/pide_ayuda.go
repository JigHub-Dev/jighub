package api

// Proyectos que piden ayuda (community/pide_ayuda.go), junto a las issues para empezar.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
)

type askingJSON struct {
	Org         string   `json:"org"`
	Project     string   `json:"project"`
	Description string   `json:"description,omitempty"`
	Languages   []string `json:"languages"`
	Tasks       int      `json:"tasks"`   // issues para empezar libres
	Offered     bool     `json:"offered"` // ya te ofreciste y no está decidido
	URL         string   `json:"url"`
}

const askingRoute = "GET /api/v1/starters/projects"

// askingMax son los proyectos que se recorren por la API.
const askingMax = 200

func (a *API) registerAsking() {
	a.handle(askingRoute, a.any(a.askingList))
}

func init() {
	docs[askingRoute] = opDoc{Tag: tCommunity, Summary: "Proyectos que piden ayuda", Public: true, List: true, Perm: authz.ProjectRead, Resp: askingJSON{},
		Query: paged(
			Param{Name: "lenguaje", In: "query", Type: "string", Desc: "Por ejemplo `Go`."},
			Param{Name: "donde", In: "query", Type: "string", Enum: []string{"todo"}, Desc: "Con token, `todo` suma los proyectos internos y privados que puede leer."}),
		Desc: "Los proyectos que marcaron que buscan ayuda, los que la marcaron hace menos primero, con cuántas issues para empezar tienen libres. Para ofrecerte: `POST /api/v1/projects/{org}/{proyecto}/help-offers`."}
}

func (a *API) askingList(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	q := r.URL.Query()
	aq := community.AskingQuery{Language: community.CleanFilter(q.Get("lenguaje")), Limit: askingMax}
	switch q.Get("donde") {
	case "", "todo":
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "donde", []string{"todo"})
		return
	}
	if !c.actor.IsAnonymous() {
		u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		root := community.Root(u)
		aq.Viewer = &root
		if q.Get("donde") == "todo" {
			visible, err := a.d.Authz.VisibleProjects(r.Context(), c.actor)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
				return
			}
			for _, p := range visible {
				aq.Readable = append(aq.Readable, p.ID)
			}
		}
	}
	list, _, err := com.AskingForHelp(r.Context(), aq)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]askingJSON, 0, len(list))
	for _, p := range list {
		out = append(out, askingJSON{Org: p.OrgSlug, Project: p.Slug, Description: p.Description, Languages: append([]string{}, p.Languages...),
			Tasks: p.Tasks, Offered: p.Offered, URL: a.webURL("/" + p.OrgSlug + "/" + p.Slug + "/ofrecimientos")})
	}
	key := func(x askingJSON) string { return x.Org + "/" + x.Project }
	if page, good := paginate(w, r, out, key, seqKey); good {
		ok(w, page)
	}
}
