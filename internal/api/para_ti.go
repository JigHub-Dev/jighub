package api

// «Para ti»: proyectos que la cuenta no destaca ni observa todavía y que tocan lo que sigue, cada uno con sus razones.
//
//	GET /api/v1/explore/for-you

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
)

func (a *API) forYou(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	// El mismo alcance que la galería: en la nube, los públicos que piden aparecer; en una instalación de empresa, lo que se
	// puede leer (con un token, sus límites).
	var only []uuid.UUID
	if !a.com.Cloud {
		visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
			return
		}
		only = make([]uuid.UUID, len(visible)) // nunca nil: sin nada que leer, no sale nada
		for i, p := range visible {
			only[i] = p.ID
		}
	}
	found, err := com.ForYou(ctx, u.ID, only, community.ForYouMax)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	pg, good := paginate(w, r, found, func(s community.Suggestion) string { return s.ID.String() }, seqKey)
	if !good {
		return
	}
	ids := make([]uuid.UUID, len(pg.Data))
	for i, s := range pg.Data {
		ids[i] = s.ID
	}
	cards, err := com.CardsOf(ctx, ids)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	byID := make(map[uuid.UUID]community.Card, len(cards))
	for _, cd := range cards {
		byID[cd.Project.ID] = cd
	}
	out := Page[exploreProjectJSON]{Data: []exploreProjectJSON{}, NextCursor: pg.NextCursor}
	for _, s := range pg.Data {
		if cd, found := byID[s.ID]; found {
			item := a.exploreItems([]community.Card{cd})[0]
			item.Reasons = s.Reasons
			out.Data = append(out.Data, item)
		}
	}
	ok(w, out)
}
