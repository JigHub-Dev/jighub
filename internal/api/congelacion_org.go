package api

// Las congelaciones de toda una organización (docs/diseno/VENTANAS-DE-CONGELACION.md). Ponerlas y quitarlas es de un dueño, con
// org.freeze marcado en su token.

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
)

type orgFreezeJSON struct {
	ID string `json:"id"`
	// Trunk vacío es cada proyecto entero.
	Trunk    string    `json:"trunk"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Reason   string    `json:"reason"`
	Active   bool      `json:"active"`
	Weekly   bool      `json:"weekly,omitempty"`
	// Projects es en cuántos proyectos está puesta.
	Projects  int      `json:"projects"`
	CreatedBy string   `json:"created_by,omitempty"`
	Exempt    []string `json:"exempt,omitempty"`
	URL       string   `json:"url,omitempty"` // la página web; va al ponerla
}

func init() {
	docs["GET /api/v1/orgs/{org}/freezes"] = opDoc{Tag: tTronco, Summary: "Congelaciones de toda la organización", Perm: authz.OrgRead, Resp: Page[orgFreezeJSON]{}, Query: paged(),
		Desc: "Las que rigen y las que vienen, puestas para todos los proyectos. Cada proyecto las enseña además en sus `freezes` con `from_org`. "}
	const who = "Pide `org.freeze` marcado (token personal o sesión de `jh` de un dueño) y sin recortar a proyectos: la cuenta de un agente no puede."
	docs["POST /api/v1/orgs/{org}/freezes"] = opDoc{Tag: tTronco, Summary: "Congelar toda la organización", Perm: authz.OrgFreeze, Body: freezeIn{}, Resp: orgFreezeJSON{}, Status: 201,
		Desc: "La pone en cada proyecto sin archivar (y en los que nazcan mientras dure). `trunk` vacío es el proyecto entero; si no, `principal`. " + who}
	docs["DELETE /api/v1/orgs/{org}/freezes/{id}"] = opDoc{Tag: tTronco, Summary: "Quitar una congelación de la organización", Perm: authz.OrgFreeze, NoContent: true,
		Desc: "La quita de todos los proyectos a la vez. " + who}
}

func (a *API) orgFreezeList(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.freezeReady(w) {
		return
	}
	windows, err := a.freeze.ListOrg(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las ventanas.")
		return
	}
	out := []orgFreezeJSON{}
	for _, x := range windows {
		out = append(out, a.orgFreezeOut(x))
	}
	key := func(v orgFreezeJSON) string { return v.StartsAt.Format("2006-01-02T15:04:05.000000000Z") + "|" + v.ID }
	if pg, good := paginate(w, r, out, key, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) orgFreezeOut(x congelacion.OrgWindow) orgFreezeJSON {
	return orgFreezeJSON{ID: x.ID.String(), Trunk: x.Trunk, StartsAt: x.Starts.UTC(), EndsAt: x.Ends.UTC(), Reason: x.Reason,
		Active: x.Active(a.freeze.Now()), Weekly: x.Weekly, Projects: x.Projects, CreatedBy: x.CreatedBy, Exempt: x.ExemptHandles}
}

// orgForFreeze es la organización de la ruta si quien llama puede congelarla entera.
func (a *API) orgForFreeze(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return org, false
	}
	if err == nil {
		if a.freeze != nil && a.freeze.ManagesOrg(r.Context(), c.actor, org.ID) {
			return org, true
		}
		if role, rerr := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			if a.freezeReady(w) {
				a.deny(w, r, c, authz.OrgFreeze, "org", org.Slug)
			}
			return org, false
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	return org, false
}

func (a *API) orgFreezeCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForFreeze(w, r, c)
	if !good {
		return
	}
	var in freezeIn
	if !readJSON(w, r, &in) {
		return
	}
	var starts time.Time
	if in.StartsAt != nil {
		starts = *in.StartsAt
	}
	win, err := a.freeze.CreateOrg(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org,
		congelacion.Input{Trunk: in.Trunk, Starts: starts, Ends: in.EndsAt, Reason: in.Reason, Exempt: in.Exempt, Weekly: in.Weekly})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	view := a.orgFreezeOut(win)
	view.URL = a.webURL("/orgs/" + org.Slug + "/congelacion")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (a *API) orgFreezeDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForFreeze(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa ventana.")
		return
	}
	if err := a.freeze.EndOrg(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
