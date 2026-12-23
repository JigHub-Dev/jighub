package api

// Lo que la persona sigue en el código, en todos sus proyectos: verlo y quitarlo (internal/pathwatch).

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/pathwatch"
)

type myWatchJSON struct {
	ID string `json:"id"`
	// Kind es «ruta», «funcion» o «lineas».
	Kind      string `json:"kind"`
	Project   string `json:"project,omitempty"`
	Path      string `json:"path,omitempty"`
	Symbol    string `json:"symbol,omitempty"`
	FromLine  int    `json:"from_line,omitempty"`
	ToLine    int    `json:"to_line,omitempty"`
	WholeFile bool   `json:"whole_file,omitempty"`
	WithUsers bool   `json:"with_users,omitempty"`
	// Hidden: es de un proyecto que ya no puedes leer; no se dice nada más y puedes quitarlo.
	Hidden bool `json:"hidden,omitempty"`
}

type myWatchesJSON struct {
	Watches []myWatchJSON `json:"watches"`
}

func (a *API) registerMyWatches() {
	a.handle("GET /api/v1/user/watches", a.need(a.myWatches))
	a.handle("DELETE /api/v1/user/watches/{id}", a.need(a.myWatchDelete))
}

// watchesOf resuelve la persona de la petición con ese permiso.
func (a *API) watchesOf(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (uuid.UUID, bool) {
	if a.com.Pool == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return uuid.Nil, false
	}
	u, good := a.self(w, r, c, act)
	if !good {
		return uuid.Nil, false
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "Los avisos son de personas: un agente consume eventos por la API.")
		return uuid.Nil, false
	}
	return u.ID, true
}

// readableNames son los «org/proyecto» de los proyectos que quien llama puede leer con ese token.
func (a *API) readableNames(ctx context.Context, c caller, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	visible, err := a.d.Authz.VisibleAmong(ctx, c.actor, ids)
	if err != nil {
		return nil, err
	}
	slugs, err := a.d.Q.ListOrgSlugsOfProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	orgs := make(map[uuid.UUID]string, len(slugs))
	for _, o := range slugs {
		orgs[o.ID] = o.OrgSlug
	}
	names := make(map[uuid.UUID]string, len(visible))
	for _, p := range visible {
		if a.can(ctx, c, authz.ProjectRead, p) {
			names[p.ID] = orgs[p.ID] + "/" + p.Slug
		}
	}
	return names, nil
}

func (a *API) myWatches(w http.ResponseWriter, r *http.Request, c caller) {
	user, good := a.watchesOf(w, r, c, authz.UserRead)
	if !good {
		return
	}
	ctx := r.Context()
	failRead := func(err error) {
		slog.ErrorContext(ctx, "api: lo que sigues", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que sigues.")
	}
	items, err := pathwatch.Mine(ctx, a.com.Pool, user)
	if err != nil {
		failRead(err)
		return
	}
	ids := make([]uuid.UUID, len(items))
	for i, x := range items {
		ids[i] = x.Project
	}
	names := map[uuid.UUID]string{}
	// Con el código cerrado, los nombres de archivo solo se le dicen a quien puede llegar a él.
	if len(ids) > 0 && (!authz.CodeRestricted() || authz.MayReachJigd(ctx, c.actor)) {
		if names, err = a.readableNames(ctx, c, ids); err != nil {
			failRead(err)
			return
		}
	}
	out := myWatchesJSON{Watches: []myWatchJSON{}}
	for _, x := range pathwatch.Named(items, names) {
		out.Watches = append(out.Watches, myWatchJSON{ID: x.ID, Kind: x.Kind, Project: x.Name, Path: x.Path, Symbol: x.Symbol,
			FromLine: x.From, ToLine: x.To, WholeFile: x.Lost, WithUsers: x.Users, Hidden: x.Hidden})
	}
	ok(w, out)
}

func (a *API) myWatchDelete(w http.ResponseWriter, r *http.Request, c caller) {
	user, good := a.watchesOf(w, r, c, authz.UserNotifications)
	if !good {
		return
	}
	removed, err := pathwatch.Forget(r.Context(), a.com.Pool, user, r.PathValue("id"))
	if err != nil {
		slog.ErrorContext(r.Context(), "api: quitar lo que sigues", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo quitar.")
		return
	}
	if !removed {
		fail(w, http.StatusNotFound, "not_found", "No sigues eso.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
