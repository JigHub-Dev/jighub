package api

// Direcciones de antes de una organización o una cuenta renombrada (accounts/renombrar.go). Solo se redirigen las lecturas, y
// solo a quien puede ver el destino; a los demás les contesta la ruta como a un nombre que no existe.

import (
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// followRenamedOrg cubre GET /api/v1/orgs/{org}... y /api/v1/projects/{org}/{project}...
func (a *API) followRenamedOrg(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		org, renamed := accounts.FormerOrg(r.Context(), a.d.Q, r.PathValue("org"))
		if !renamed {
			h(w, r)
			return
		}
		c, ok := a.authenticate(w, r)
		if !ok {
			return
		}
		if !a.seesRenamed(r, c, org) {
			h(w, r)
			return
		}
		redirectSegment(w, r, 4, org.Slug) // «/api/v1/{orgs|projects}/{org}»
	}
}

func (a *API) seesRenamed(r *http.Request, c caller, org store.Organization) bool {
	ctx := r.Context()
	if slug := r.PathValue("project"); slug != "" {
		p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if err != nil {
			_, _, visible := accounts.MovedProject(ctx, a.d.Q, a.d.Authz, org.ID, slug, c.actor)
			return visible
		}
		return a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p))
	}
	return !org.Private || a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID))
}

// followRenamedUser cubre GET /api/v1/users/{user}...
func (a *API) followRenamedUser(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, renamed := accounts.FormerUser(r.Context(), a.d.Q, r.PathValue("user"))
		if !renamed || a.com.Com == nil {
			h(w, r)
			return
		}
		c, ok := a.authenticate(w, r)
		if !ok {
			return
		}
		if !a.com.Com.CanSeeProfile(r.Context(), c.actor, u) {
			h(w, r)
			return
		}
		redirectSegment(w, r, 4, u.Handle)
	}
}

// redirectSegment cambia el trozo n de la ruta (el nombre de antes) y lleva allí, sin caché: el nombre puede volver.
func redirectSegment(w http.ResponseWriter, r *http.Request, n int, name string) {
	parts := strings.Split(r.URL.EscapedPath(), "/")
	if len(parts) <= n {
		return
	}
	parts[n] = url.PathEscape(name)
	target := strings.Join(parts, "/")
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusTemporaryRedirect)
}
