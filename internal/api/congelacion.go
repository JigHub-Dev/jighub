package api

// Ventanas de congelación por la API (docs/diseno/VENTANAS-DE-CONGELACION.md). El pase para saltarse una se abre solo desde la
// web: es una decisión de una persona, con su sesión, no de un token.

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
)

type freezeJSON struct {
	ID string `json:"id"`
	// Trunk vacío es todo el proyecto.
	Trunk    string    `json:"trunk"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Reason   string    `json:"reason"`
	Active   bool      `json:"active"`
	// BlocksJig dice si además de la web y la API frena a `jig` desde otra máquina.
	BlocksJig bool `json:"blocks_jig"`
	// CreatedBy, Exempt y Passes solo van a quien puede meter cambios en el proyecto.
	CreatedBy string           `json:"created_by,omitempty"`
	Exempt    []string         `json:"exempt,omitempty"`
	Passes    []freezePassJSON `json:"passes,omitempty"`
}

type freezePassJSON struct {
	Handle    string    `json:"handle"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expires_at"`
}

type freezeIn struct {
	Trunk    string     `json:"trunk,omitempty"` // vacío es todo el proyecto
	StartsAt *time.Time `json:"starts_at,omitempty"`
	EndsAt   time.Time  `json:"ends_at"`
	Reason   string     `json:"reason"`
	Exempt   []string   `json:"exempt,omitempty"`
}

// SetFreeze engancha las ventanas de congelación.
func (a *API) SetFreeze(s *congelacion.Service) { a.freeze = s }

func (a *API) registerFreeze() {
	a.handle("GET /api/v1/projects/{org}/{project}/freezes", a.need(a.freezeList))
	a.handle("POST /api/v1/projects/{org}/{project}/freezes", a.need(a.freezeCreate))
	a.handle("DELETE /api/v1/projects/{org}/{project}/freezes/{id}", a.need(a.freezeDelete))
}

func (a *API) freezeReady(w http.ResponseWriter) bool {
	if a.freeze == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece las ventanas de congelación por la API.")
		return false
	}
	return true
}

func (a *API) freezeOut(w congelacion.Window, member bool) freezeJSON {
	j := freezeJSON{ID: w.ID.String(), Trunk: w.Trunk, StartsAt: w.Starts.UTC(), EndsAt: w.Ends.UTC(), Reason: w.Reason,
		Active: w.Active(a.freeze.Now()), BlocksJig: w.Trunk == "" && a.freeze.ByNetwork}
	if !member {
		return j
	}
	j.CreatedBy, j.Exempt = w.CreatedBy, w.ExemptHandles
	for _, p := range w.Passes {
		j.Passes = append(j.Passes, freezePassJSON{Handle: p.Handle, Reason: p.Reason, ExpiresAt: p.Expires.UTC()})
	}
	return j
}

func (a *API) freezeList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.freezeReady(w) {
		return
	}
	windows, err := a.freeze.List(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las ventanas.")
		return
	}
	member := a.can(r.Context(), c, authz.ProjectLand, p)
	out := []freezeJSON{}
	for _, x := range windows {
		out = append(out, a.freezeOut(x, member))
	}
	// La lista viene por principio e identificador; la clave escribe la fecha con ancho fijo para que ordene igual.
	key := func(v freezeJSON) string { return v.StartsAt.Format("2006-01-02T15:04:05.000000000Z") + "|" + v.ID }
	if pg, good := paginate(w, r, out, key, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) freezeCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.freezeReady(w) {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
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
	win, err := a.freeze.Create(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p,
		congelacion.Input{Trunk: in.Trunk, Starts: starts, Ends: in.EndsAt, Reason: in.Reason, Exempt: in.Exempt})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.freezeOut(win, true))
}

func (a *API) freezeDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.freezeReady(w) {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa ventana.")
		return
	}
	if err := a.freeze.End(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
