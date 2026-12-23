package api

// La página de estado del servicio y sus incidentes por la API: /api/v1/instance/status-page, lo mismo que /admin/estado
// (internal/accounts/incidentes.go). Solo para la persona que administra la instalación.

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/estado"
)

const (
	instanceStatusPath    = "/api/v1/instance/status-page"
	instanceIncidentsPath = instanceStatusPath + "/incidents"
)

// ServiceStatusTools es lo que la web le presta a la API: la misma foto que sirve la página, para que un cambio se vea al
// momento.
type ServiceStatusTools struct {
	Board     *estado.Board
	Followers func(context.Context) (int, error)
}

// SetServiceStatus conecta la página de estado; sin ella las rutas contestan 503.
func (a *API) SetServiceStatus(t ServiceStatusTools) { a.serviceStatus = t }

type instanceStatusPartJSON struct {
	Part string `json:"part"`
	Name string `json:"name"`
	OK   bool   `json:"ok"`
}

type instanceIncidentUpdateJSON struct {
	Body string    `json:"body"`
	At   time.Time `json:"at"`
}

type instanceIncidentJSON struct {
	ID      string                       `json:"id"`
	Title   string                       `json:"title"`
	Part    string                       `json:"part,omitempty"`
	Opened  time.Time                    `json:"opened_at"`
	Closed  *time.Time                   `json:"closed_at,omitempty"`
	Updates []instanceIncidentUpdateJSON `json:"updates"`
}

type instanceStatusPageJSON struct {
	Public    bool                     `json:"public"`
	Followers int                      `json:"followers"`
	Parts     []instanceStatusPartJSON `json:"parts"`
	Open      []instanceIncidentJSON   `json:"open"`
	Past      []instanceIncidentJSON   `json:"past"`
}

type instanceStatusPageIn struct {
	Public *bool `json:"public"`
}

type instanceIncidentIn struct {
	Title string `json:"title"`
	Part  string `json:"part,omitempty"` // web, codigo, trabajos o vacía
	Body  string `json:"body"`
}

type instanceIncidentNoteIn struct {
	Body  string `json:"body,omitempty"`
	Close bool   `json:"close,omitempty"`
}

func (a *API) registerServiceStatus() {
	a.handle("GET "+instanceStatusPath, a.need(a.instanceStatusGet))
	a.handle("PUT "+instanceStatusPath, a.need(a.instanceStatusPut))
	a.handle("POST "+instanceIncidentsPath, a.need(a.instanceIncidentOpen))
	a.handle("POST "+instanceIncidentsPath+"/{id}", a.need(a.instanceIncidentNote))
}

// instanceStatusOperator pasa a quien administra la instalación; con false ya respondió.
func (a *API) instanceStatusOperator(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "status-page")
		return false
	}
	if a.serviceStatus.Board == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja su página de estado por la API.")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return !write || a.accountsReady(w)
}

func incidentsOut(list []estado.Incident) []instanceIncidentJSON {
	out := []instanceIncidentJSON{}
	for _, in := range list {
		x := instanceIncidentJSON{ID: in.ID.String(), Title: in.Title, Part: in.Part, Opened: in.Opened.UTC(), Updates: []instanceIncidentUpdateJSON{}}
		if !in.Closed.IsZero() {
			at := in.Closed.UTC()
			x.Closed = &at
		}
		for _, u := range in.Updates {
			x.Updates = append(x.Updates, instanceIncidentUpdateJSON{Body: u.Body, At: u.At.UTC()})
		}
		out = append(out, x)
	}
	return out
}

// instanceStatusView contesta cómo está la página, leído al momento (solo las comprobaciones salen de la caché).
func (a *API) instanceStatusView(w http.ResponseWriter, ctx context.Context, status int) {
	board := a.serviceStatus.Board
	public, err := board.Public(ctx)
	var open, past []estado.Incident
	if err == nil {
		open, past, err = board.Incidents(ctx)
	}
	followers := 0
	if err == nil && a.serviceStatus.Followers != nil {
		followers, err = a.serviceStatus.Followers(ctx)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer el estado del servicio.")
		return
	}
	out := instanceStatusPageJSON{Public: public, Followers: followers, Parts: []instanceStatusPartJSON{}, Open: incidentsOut(open), Past: incidentsOut(past)}
	for _, p := range board.Snapshot(ctx).Parts {
		out.Parts = append(out.Parts, instanceStatusPartJSON{Part: p.Key, Name: estado.PartName(p.Key), OK: p.OK})
	}
	if status == http.StatusCreated {
		created(w, out)
		return
	}
	ok(w, out)
}

// instanceStatusDone contesta a un cambio: tira la foto guardada y devuelve cómo queda.
func (a *API) instanceStatusDone(w http.ResponseWriter, r *http.Request, err error, status int) {
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.serviceStatus.Board.Invalidate()
	a.instanceStatusView(w, r.Context(), status)
}

func (a *API) instanceStatusGet(w http.ResponseWriter, r *http.Request, c caller) {
	if a.instanceStatusOperator(w, r, c, false) {
		a.instanceStatusView(w, r.Context(), http.StatusOK)
	}
}

func (a *API) instanceStatusPut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceStatusOperator(w, r, c, true) {
		return
	}
	var in instanceStatusPageIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Public == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `public`: true la publica y false la retira.")
		return
	}
	err := a.d.Accounts.SetStatusPage(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, *in.Public)
	a.instanceStatusDone(w, r, err, http.StatusOK)
}

func (a *API) instanceIncidentOpen(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceStatusOperator(w, r, c, true) {
		return
	}
	var in instanceIncidentIn
	if !readStrict(w, r, &in) {
		return
	}
	err := a.d.Accounts.OpenIncident(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, in.Title, in.Part, in.Body)
	a.instanceStatusDone(w, r, err, http.StatusCreated)
}

func (a *API) instanceIncidentNote(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceStatusOperator(w, r, c, true) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "Ese incidente no existe.")
		return
	}
	var in instanceIncidentNoteIn
	if !readStrict(w, r, &in) {
		return
	}
	err = a.d.Accounts.NoteIncident(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, id, in.Body, in.Close)
	a.instanceStatusDone(w, r, err, http.StatusOK)
}
