package api

// Ventanas de congelación por la API (docs/diseno/VENTANAS-DE-CONGELACION.md). El pase para saltarse una se abre solo desde la
// web: es una decisión de una persona, con su sesión, no de un token.

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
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
	// Weekly: al acabar se pone la siguiente, una semana después. Quitarla acaba la serie.
	Weekly bool `json:"weekly,omitempty"`
	// FromOrg: la puso la organización y solo se quita allí.
	FromOrg bool `json:"from_org,omitempty"`
	// BlocksJig dice si además de la web y la API frena a `jig` desde otra máquina.
	BlocksJig bool `json:"blocks_jig"`
	// ProposalsOpen: es de todo el proyecto y se pueden seguir subiendo versiones de propuestas (no unirlas), porque el jig de la
	// instalación las deja fuera. Si falta, no se promete.
	ProposalsOpen bool `json:"proposals_open,omitempty"`
	// JigPending: jig aplica las ventanas en esta instalación y aún no tiene esta tal cual; se reintenta solo.
	JigPending bool `json:"jig_pending,omitempty"`
	// Removing: ya se quitó, pero jig aún no lo confirmó y puede seguir frenando.
	Removing bool   `json:"removing,omitempty"`
	URL      string `json:"url,omitempty"` // la página web; va al ponerla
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
	Weekly   bool       `json:"weekly,omitempty"` // repetirla cada semana
}

// SetFreeze engancha las ventanas de congelación.
func (a *API) SetFreeze(s *congelacion.Service) { a.freeze = s }

func (a *API) registerFreeze() {
	a.handle("GET /api/v1/projects/{org}/{project}/freezes", a.need(a.freezeList))
	a.handle("POST /api/v1/projects/{org}/{project}/freezes", a.need(a.freezeCreate))
	a.handle("DELETE /api/v1/projects/{org}/{project}/freezes/{id}", a.need(a.freezeDelete))
	a.handle("GET /api/v1/orgs/{org}/freezes", a.need(a.orgFreezeList)) // congelacion_org.go
	a.registerPassRequests()                                            // pases.go
	a.handle("POST /api/v1/orgs/{org}/freezes", a.need(a.orgFreezeCreate))
	a.handle("DELETE /api/v1/orgs/{org}/freezes/{id}", a.need(a.orgFreezeDelete))
}

func (a *API) freezeReady(w http.ResponseWriter) bool {
	if a.freeze == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece las ventanas de congelación por la API.")
		return false
	}
	return true
}

func (a *API) freezeOut(ctx context.Context, w congelacion.Window, member bool) freezeJSON {
	j := freezeJSON{ID: w.ID.String(), Trunk: w.Trunk, StartsAt: w.Starts.UTC(), EndsAt: w.Ends.UTC(), Reason: w.Reason,
		Active: w.Active(a.freeze.Now()), Weekly: w.Weekly, FromOrg: w.FromOrg, BlocksJig: w.Jig || a.freeze.BlocksJig(ctx, w.Trunk), JigPending: w.Pending,
		ProposalsOpen: w.Trunk == "" && a.freeze.ProposalsOpen(ctx)}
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
		out = append(out, a.freezeOut(r.Context(), x, member))
	}
	removing, err := a.freeze.Removing(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las ventanas.")
		return
	}
	for _, x := range removing {
		out = append(out, freezeJSON{ID: x.ID.String(), Trunk: x.Trunk, StartsAt: x.Starts.UTC(), EndsAt: x.Ends.UTC(), Reason: x.Reason,
			BlocksJig: true, JigPending: true, Removing: true})
	}
	// Las dos listas vienen cada una en orden; juntas hay que rehacerlo para paginar.
	slices.SortFunc(out, func(a, b freezeJSON) int {
		if n := a.StartsAt.Compare(b.StartsAt); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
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
		congelacion.Input{Trunk: in.Trunk, Starts: starts, Ends: in.EndsAt, Reason: in.Reason, Exempt: in.Exempt, Weekly: in.Weekly})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	view := a.freezeOut(r.Context(), win, true)
	view.URL = a.projectBase(r.PathValue("org"), p.Slug) + "/congelacion"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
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
