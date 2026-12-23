package api

// Las versiones y marcadores que la persona vigila, de todos sus proyectos. Se piden y se quitan proyecto a proyecto
// (avisos.go).

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

type myReleaseWatchJSON struct {
	Project  string   `json:"project"` // organización/proyecto
	Releases bool     `json:"releases"`
	Markers  []string `json:"markers"`
	URL      string   `json:"url"`
}

// myReleaseWatches son los de quien llama en los proyectos que el token puede leer, por nombre.
func (a *API) myReleaseWatches(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if a.com.Pool == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "Los avisos son de personas: un agente consume eventos por la API.")
		return
	}
	failRead := func() {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que vigilas.")
	}
	list, err := a.relWatches().Mine(ctx, u.ID)
	if err != nil {
		failRead()
		return
	}
	ids := make([]uuid.UUID, len(list))
	for i, x := range list {
		ids[i] = x.Project
	}
	visible, err := a.d.Authz.VisibleAmong(ctx, c.actor, ids)
	if err != nil {
		failRead()
		return
	}
	slugs, err := a.d.Q.ListOrgSlugsOfProjects(ctx, ids)
	if err != nil {
		failRead()
		return
	}
	orgs := make(map[uuid.UUID]string, len(slugs))
	for _, o := range slugs {
		orgs[o.ID] = o.OrgSlug
	}
	names := make(map[uuid.UUID]string, len(visible))
	for _, p := range visible {
		// Ver el proyecto no basta: el token tiene que alcanzar a leerlo.
		if a.can(ctx, c, authz.ProjectRead, p) {
			names[p.ID] = orgs[p.ID] + "/" + p.Slug
		}
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	rows := make([]myReleaseWatchJSON, 0, len(names))
	for _, x := range list {
		name, readable := names[x.Project]
		if !readable {
			continue
		}
		markers := x.Markers
		if markers == nil {
			markers = []string{}
		}
		rows = append(rows, myReleaseWatchJSON{Project: name, Releases: x.Releases, Markers: markers, URL: base + "/" + name + "/versiones"})
	}
	slices.SortFunc(rows, func(x, y myReleaseWatchJSON) int { return cmp.Compare(x.Project, y.Project) })
	pg, good := paginate(w, r, rows, func(x myReleaseWatchJSON) string { return x.Project }, seqKey)
	if !good {
		return
	}
	ok(w, pg)
}
