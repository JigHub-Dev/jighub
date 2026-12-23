package api

// «Para empezar» por la API: las issues abiertas que alguien nuevo puede tomar, entre proyectos públicos. Son las mismas y con
// los mismos filtros que la pantalla de la web (internal/community/paraempezar.go).

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/labels"
	"jighub/internal/store"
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

// starterProject resuelve ?proyecto=org/proyecto. Sin lectura responde 404 igual que si no existiera.
func (a *API) starterProject(w http.ResponseWriter, r *http.Request, c caller, name string) (uuid.UUID, bool) {
	orgSlug, slug, _ := strings.Cut(name, "/")
	ctx := r.Context()
	if org, err := a.d.Q.GetOrgBySlug(ctx, orgSlug); err == nil {
		if p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug}); err == nil && p.JigdDoubtMs == nil && a.can(ctx, c, authz.ProjectRead, p) {
			return p.ID, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
	return uuid.Nil, false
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
	if name := q.Get("proyecto"); name != "" {
		p, good := a.starterProject(w, r, c, name)
		if !good {
			return
		}
		sq.Project = &p
	}
	switch audience {
	case "agentes":
		sq.Label = labels.AgentReady
	case "", "personas":
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "para", []string{"personas", "agentes"})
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
