package api

// Lectura de los colaboradores externos (docs/diseno/colaboradores-externos.md).

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

type outsideJSON struct {
	Handle      string              `json:"handle"`
	DisplayName string              `json:"display_name"`
	Kind        string              `json:"kind"`
	Responsible string              `json:"responsible,omitempty"`
	Disabled    bool                `json:"disabled"`
	Access      []outsideAccessJSON `json:"access"`
}

type outsideAccessJSON struct {
	Project string    `json:"project"`
	Role    string    `json:"role"`
	Since   time.Time `json:"since"`
	// ExpiresAt es cuándo caduca el acceso; no sale si no caduca.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Como en la web, para una persona dueña; también quien puede quitarlos con org.outside.remove. El token no puede estar
// limitado a unos proyectos.
func (a *API) outsideCollaborators(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar tu rol.")
		return
	}
	owner := c.actor.IsHuman() && role == authz.RoleOwner
	if !owner && !a.d.Authz.Can(r.Context(), c.actor, authz.OrgOutsideRemove, authz.OrgRes(org.ID)) || c.actor.Token.ProjectBounded(org.ID) {
		a.deny(w, r, c, authz.OrgRead, "org", org.Slug)
		return
	}
	rows, err := accounts.OutsideOf(r.Context(), a.d.Q, org.ID, math.MaxInt32, 0)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los colaboradores externos.")
		return
	}
	out := make([]outsideJSON, len(rows))
	for i, o := range rows {
		j := outsideJSON{Handle: o.Handle, DisplayName: o.DisplayName, Kind: o.Kind, Responsible: o.Responsible, Disabled: o.DisabledAt.Valid, Access: []outsideAccessJSON{}}
		for _, x := range o.Access {
			j.Access = append(j.Access, outsideAccessJSON{Project: x.Slug, Role: x.Role, Since: accounts.OutsideSince(x), ExpiresAt: accounts.OutsideExpires(x)})
		}
		out[i] = j
	}
	slices.SortFunc(out, func(x, y outsideJSON) int { return strings.Compare(x.Handle, y.Handle) })
	if pg, good := paginate(w, r, out, func(o outsideJSON) string { return o.Handle }, ascKey); good {
		ok(w, pg)
	}
}
