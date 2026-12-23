package api

// Quién sigue a una cuenta y a quién sigue (community/listas_seguir.go), con las mismas reglas que la web:
//
//	GET /api/v1/users/{user}/followers   quién la sigue
//	GET /api/v1/users/{user}/following   a quién sigue: cuentas y organizaciones

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
)

type accountRefJSON struct {
	Kind        string `json:"kind"` // person | agent | org
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name"`
	URL         string `json:"url"`
}

func (a *API) registerFollowLists() {
	a.handle("GET /api/v1/users/{user}/followers", a.any(a.followList((*community.Service).Followers)))
	a.handle("GET /api/v1/users/{user}/following", a.any(a.followList((*community.Service).Following)))
}

func (a *API) followList(list func(*community.Service, context.Context, authz.Actor, uuid.UUID) ([]community.FollowEntry, error)) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		ctx := r.Context()
		com, good := a.community(w)
		if !good {
			return
		}
		actor := c.actor
		if a.viewer(ctx, c) == nil { // sin `user.read` se mira como sin cuenta
			actor = authz.Anonymous()
		}
		who, _, good := a.profileTarget(w, r, com, actor, community.TieNone)
		if !good {
			return
		}
		entries, err := list(com, ctx, actor, who.ID)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		out := make([]accountRefJSON, 0, len(entries))
		for _, e := range entries {
			path := "/u/" + e.Handle
			if e.Kind == "org" {
				path = "/" + e.Handle
			}
			out = append(out, accountRefJSON{Kind: e.Kind, Handle: e.Handle, DisplayName: e.DisplayName, URL: a.webURL(path)})
		}
		if page, good := paginate(w, r, out, func(x accountRefJSON) string { return x.Kind + ":" + x.Handle }, seqKey); good {
			ok(w, page)
		}
	}
}
