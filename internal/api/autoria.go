package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/autoria"
)

// Los nombres de jig sin vincular de una organización (internal/autoria). Solo lectura: de quién es un cambio lo decide una
// persona con su sesión, nunca un token, así que vincular y quitar vínculos se hace en la web (Ajustes → Autoría).

func (a *API) registerAuthorship() {
	a.handle("GET /api/v1/orgs/{org}/unlinked-names", a.need(a.unlinkedNames))
}

type unlinkedNameJSON struct {
	Name     string    `json:"name"`
	Changes  int64     `json:"changes"`
	Projects []string  `json:"projects"`
	LastAt   time.Time `json:"last_change_at"`
	// DeclaredOnly: el nombre no es de ningún agente; solo sale como la persona responsable que declaró alguno.
	DeclaredOnly bool `json:"declared_only"`
}

// unlinkedNames pide lo mismo que la web: una persona que administra la organización. Un token limitado a proyectos no sirve,
// porque la lista sale de todos los de la organización.
func (a *API) unlinkedNames(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar tu rol.")
		return
	}
	if !c.actor.IsHuman() || role != authz.RoleOwner || c.actor.Token != nil && len(c.actor.Token.ProjectIDs) > 0 {
		a.deny(w, r, c, authz.OrgRead, "org", org.Slug)
		return
	}
	rows, err := (&autoria.Service{Q: a.d.Q}).Sueltos(r.Context(), []uuid.UUID{org.ID})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los nombres.")
		return
	}
	out := make([]unlinkedNameJSON, len(rows))
	for i, n := range rows {
		out[i] = unlinkedNameJSON{Name: n.Name, Changes: n.Changes, Projects: n.Projects, LastAt: n.LastAt.Time, DeclaredOnly: !n.AsAgent}
	}
	slices.SortFunc(out, func(x, y unlinkedNameJSON) int { return strings.Compare(x.Name, y.Name) })
	if pg, good := paginate(w, r, out, func(n unlinkedNameJSON) string { return n.Name }, ascKey); good {
		ok(w, pg)
	}
}
