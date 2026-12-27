package api

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/db"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const projectRoute = "GET /api/v1/projects/{org}/{project}"

// entrada lee de una vez la ficha y el proyecto de quien llega con ficha y, con los dos, lo que se preguntará de sus permisos:
// la puerta de la ruta y el handler lo encuentran recordado. Aquí no se decide nada. false: la ficha no vale y ya se contestó.
func (a *API) entrada(w http.ResponseWriter, r *http.Request, org uuid.UUID, slug string) (*http.Request, bool) {
	if r.Header.Get("Authorization") == "" || !db.Remembering(r.Context()) {
		return r, true
	}
	var c caller
	var good bool
	var p store.Project
	var missing error
	_ = db.Juntas(r.Context(),
		func(ctx context.Context) error {
			c, good = a.authenticate(w, r.WithContext(ctx))
			return nil
		},
		func(ctx context.Context) error {
			p, missing = a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org, Slug: slug})
			return nil
		})
	if !good {
		return r, false
	}
	r = r.WithContext(context.WithValue(r.Context(), authedKey{}, c))
	if missing == nil {
		reads := []func(context.Context) error{func(ctx context.Context) error {
			a.d.Authz.AdelantarSobre(ctx, c.actor, authz.ProjectRes(p))
			return nil
		}}
		// La ficha del proyecto dice además si jig aún no confirmó que dejó de ser público (projectView).
		if r.Pattern == projectRoute && p.Visibility != authz.VisPublic {
			reads = append(reads, func(ctx context.Context) error { _, _ = a.d.Q.IsClosePending(ctx, p.JigdProject); return nil })
		}
		_ = db.Juntas(r.Context(), reads...)
		// Decidir pregunta todas las reglas de la organización de una vez (authz.juntar), la política de fichas incluida.
		a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p))
	}
	return r, true
}

// followMoved manda una lectura con la dirección de antes de un proyecto traspasado a la de ahora (307), solo a quien puede
// verlo. A los demás les responde como a un proyecto que no existe.
func (a *API) followMoved(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
		if err != nil {
			h(w, r)
			return
		}
		slug := r.PathValue("project")
		r, ok := a.entrada(w, r, org.ID, slug)
		if !ok {
			return
		}
		// Primero, sin autenticar: casi ninguna petición es de una dirección traspasada.
		if _, moved, _ := accounts.MovedProject(r.Context(), a.d.Q, a.d.Authz, org.ID, slug, authz.Anonymous()); !moved {
			h(w, r)
			return
		}
		c, ok := a.authenticate(w, r)
		if !ok {
			return
		}
		p, _, visible := accounts.MovedProject(r.Context(), a.d.Q, a.d.Authz, org.ID, slug, c.actor)
		var dest store.Organization
		if visible {
			dest, err = a.d.Q.GetOrg(r.Context(), p.OrgID)
		}
		if !visible || err != nil {
			// Como una dirección que nunca existió: contesta la ruta de siempre, con quien ya se identificó.
			h(w, r.WithContext(context.WithValue(r.Context(), authedKey{}, c)))
			return
		}
		// «/api/v1/projects/{org}/{project}/resto»
		target := "/api/v1/projects/" + dest.Slug + "/" + p.Slug
		if parts := strings.SplitN(r.URL.EscapedPath(), "/", 7); len(parts) == 7 {
			target += "/" + parts[6]
		}
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	}
}
