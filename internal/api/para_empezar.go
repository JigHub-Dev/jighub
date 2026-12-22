package api

// «Para empezar» por la API: las issues abiertas que alguien nuevo puede tomar, entre proyectos públicos. Son las mismas y con
// los mismos filtros que la pantalla de la web (internal/community/paraempezar.go).

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/labels"
)

// startersMax son las issues que se recorren por la API.
const startersMax = 200

type starterJSON struct {
	Org       string    `json:"org"`
	Project   string    `json:"project"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Labels    []string  `json:"labels"`
	Languages []string  `json:"languages"`
	Comments  int       `json:"comments"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"`
}

func (a *API) registerStarters() {
	a.handle("GET /api/v1/starters", a.any(a.starterList))
}

func (a *API) starterList(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	q := r.URL.Query()
	// Sin decir para quién, un agente ve las suyas y una persona las de personas.
	audience := q.Get("para")
	if audience == "" && c.actor.Kind == "agent" {
		audience = "agentes"
	}
	sq := community.StarterQuery{Label: labels.FirstChange, Language: community.CleanFilter(q.Get("lenguaje")), Limit: startersMax}
	switch audience {
	case "agentes":
		sq.Label = labels.AgentReady
	case "", "personas":
	default:
		fail(w, http.StatusBadRequest, "invalid_request", "para es «personas» o «agentes».")
		return
	}
	if !c.actor.IsAnonymous() {
		u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		root := community.Root(u)
		sq.Viewer = &root
	}
	res, err := com.Starters(r.Context(), sq)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]starterJSON, 0, len(res.Items))
	for _, it := range res.Items {
		names := make([]string, 0, len(it.Labels))
		for _, l := range it.Labels {
			names = append(names, l.Name)
		}
		out = append(out, starterJSON{Org: it.OrgSlug, Project: it.ProjectSlug, Number: int(it.Number), Title: it.Title, Labels: names,
			Languages: append([]string{}, it.Languages...), Comments: it.Comments, CreatedAt: it.CreatedAt,
			URL: a.webURL("/" + it.OrgSlug + "/" + it.ProjectSlug + "/issues/" + strconv.Itoa(int(it.Number)))})
	}
	key := func(s starterJSON) string { return s.Org + "/" + s.Project + "#" + strconv.Itoa(s.Number) }
	if page, good := paginate(w, r, out, key, seqKey); good {
		ok(w, page)
	}
}
