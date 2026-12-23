package api

// Los destacados y las listas que enseña el perfil de otra cuenta (/u/{nombre}) y las listas de la página de una organización,
// con las mismas reglas que la web. Solo se leen.
//
//	GET /api/v1/users/{user}/starred   lo que destacó y puedes leer
//	GET /api/v1/users/{user}/lists     sus listas públicas
//	GET /api/v1/orgs/{org}/lists       las listas públicas de la organización

import (
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

type starredRefJSON struct {
	Project     string `json:"project"` // organización/proyecto
	Description string `json:"description,omitempty"`
	Stars       int    `json:"stars"`
	URL         string `json:"url"`
}

type publicListJSON struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Projects    []string `json:"projects"` // los que puedes leer, en orden
	URL         string   `json:"url"`
}

type publicListsJSON struct {
	Data []publicListJSON `json:"data"`
}

func (a *API) registerPublicLists() {
	a.handle("GET /api/v1/users/{user}/starred", a.any(a.userStarred))
	a.handle("GET /api/v1/users/{user}/lists", a.any(a.userLists))
	a.handle("GET /api/v1/orgs/{org}/lists", a.any(a.orgLists))
}

func init() {
	docs["GET /api/v1/users/{user}/starred"] = opDoc{Tag: tCommunity, Summary: "Lo que destacó una cuenta", Public: true, List: true, Resp: starredRefJSON{}, Query: paged(),
		Desc: "Los proyectos que destacó y quien llama puede leer, el más reciente primero. 404 si el perfil no se ve."}
	docs["GET /api/v1/users/{user}/lists"] = opDoc{Tag: tCommunity, Summary: "Las listas públicas de una cuenta", Public: true, Resp: publicListsJSON{},
		Desc: "Cada una con sus proyectos, solo los que quien llama puede leer. Las privadas no salen (las tuyas, en `/user/lists`). 404 si el perfil no se ve."}
	docs["GET /api/v1/orgs/{org}/lists"] = opDoc{Tag: tCommunity, Summary: "Las listas públicas de una organización", Public: true, Resp: publicListsJSON{},
		Desc: "Cada una con los proyectos públicos de la organización que tiene. 404 si la organización no se ve."}
}

// otherProfile es la cuenta de la ruta y los proyectos que quien llama puede leer. Sin `user.read` se mira como sin cuenta.
func (a *API) otherProfile(w http.ResponseWriter, r *http.Request, c caller) (*community.Service, store.User, []store.Project, bool) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return nil, store.User{}, nil, false
	}
	actor := c.actor
	if a.viewer(ctx, c) == nil {
		actor = authz.Anonymous()
	}
	who, _, good := a.profileTarget(w, r, com, actor, community.TieNone)
	if !good {
		return nil, who, nil, false
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return nil, who, nil, false
	}
	return com, who, visible, true
}

func (a *API) userStarred(w http.ResponseWriter, r *http.Request, c caller) {
	com, who, visible, good := a.otherProfile(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	starred, err := a.d.Q.ListStarredProjectIDs(ctx, store.ListStarredProjectIDsParams{UserID: who.ID, Limit: starsMax})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los destacados.")
		return
	}
	readable := map[uuid.UUID]bool{}
	for _, p := range visible {
		readable[p.ID] = true
	}
	ids := slices.DeleteFunc(starred, func(id uuid.UUID) bool { return !readable[id] })
	cards, err := com.CardsOf(ctx, ids) // como la web: lo cerrado a todos no sale
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	byID := map[uuid.UUID]community.Card{}
	for _, x := range cards {
		byID[x.Project.ID] = x
	}
	out := []starredRefJSON{}
	for _, id := range ids {
		if x, seen := byID[id]; seen {
			name := x.OrgSlug + "/" + x.Project.Slug
			out = append(out, starredRefJSON{Project: name, Description: x.Project.Description, Stars: x.Stars, URL: a.webURL("/" + name)})
		}
	}
	if page, good := paginate(w, r, out, func(x starredRefJSON) string { return x.Project }, seqKey); good {
		ok(w, page)
	}
}

// publicLists arma las listas públicas de un dueño con los nombres que names deja ver.
func (a *API) publicLists(ctx context.Context, com *community.Service, o community.Owner, base string, names map[uuid.UUID]string) (publicListsJSON, error) {
	out := publicListsJSON{Data: []publicListJSON{}}
	lists, err := com.ListsOf(ctx, o, false)
	for i := 0; err == nil && i < len(lists); i++ {
		var ids []uuid.UUID
		ids, err = com.ListItems(ctx, lists[i].ID)
		out.Data = append(out.Data, publicListJSON{Slug: lists[i].Slug, Name: lists[i].Name, Description: lists[i].Description,
			Projects: named(ids, names), URL: a.webURL(base + "/" + lists[i].Slug)})
	}
	return out, err
}

func (a *API) userLists(w http.ResponseWriter, r *http.Request, c caller) {
	com, who, _, good := a.otherProfile(w, r, c)
	if !good {
		return
	}
	names, err := a.projectNames(r.Context(), c.actor)
	var out publicListsJSON
	if err == nil {
		out, err = a.publicLists(r.Context(), com, community.UserOwner(who.ID), "/u/"+who.Handle+"/listas", names)
	}
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	ok(w, out)
}

func (a *API) orgLists(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	actor := c.actor
	if a.viewer(ctx, c) == nil {
		actor = authz.Anonymous()
	}
	org, _, good := a.orgTarget(w, r, com, actor, community.TieNone)
	if !good {
		return
	}
	projects, err := a.d.Q.ListPublicProjectsOfOrg(ctx, org.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	names := map[uuid.UUID]string{}
	for _, p := range slices.DeleteFunc(projects, authz.Hidden) {
		names[p.ID] = org.Slug + "/" + p.Slug
	}
	out, err := a.publicLists(ctx, com, community.OrgOwner(org.ID), "/orgs/"+org.Slug+"/listas", names)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	ok(w, out)
}
