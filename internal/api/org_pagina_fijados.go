package api

// Los proyectos fijados en la página de una organización (`pins` de PATCH /orgs/{org}/profile). Las reglas son las de la web:
// hasta 6, públicos y de la organización; lo que ya estaba fijado puede quedarse.

import (
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/store"
)

var badPins = campoerr.Dato{Field: "pins", Expected: "proyectos públicos de la organización, como organización/proyecto", Max: community.MaxPins}

// orgPins resuelve la lista entera antes de escribir nada. Devuelve false si ya contestó.
func (a *API) orgPins(w http.ResponseWriter, r *http.Request, com *community.Service, org store.Organization, refs []string) ([]uuid.UUID, bool) {
	ctx := r.Context()
	if len(refs) > community.MaxPins {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Se pueden fijar hasta 6 proyectos.", badPins)
		return nil, false
	}
	public, err := a.projectNames(ctx, authz.Anonymous())
	if err != nil {
		a.failCommunity(w, err)
		return nil, false
	}
	current, err := com.PinsRaw(ctx, community.OrgOwner(org.ID))
	if err != nil {
		a.failCommunity(w, err)
		return nil, false
	}
	out := []uuid.UUID{}
	for _, ref := range refs {
		found := uuid.Nil
		for id, name := range public {
			if strings.EqualFold(name, strings.TrimSpace(ref)) && (strings.HasPrefix(name, org.Slug+"/") || slices.Contains(current, id)) {
				found = id
			}
		}
		if found == uuid.Nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "No se puede fijar "+ref+": solo proyectos públicos de la organización.", badPins)
			return nil, false
		}
		if slices.Contains(out, found) {
			invalidProfile(w, "Un proyecto no se puede fijar dos veces.")
			return nil, false
		}
		out = append(out, found)
	}
	return out, true
}
