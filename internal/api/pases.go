package api

// Pedir un pase para saltarse una congelación (internal/congelacion/peticiones.go). Pedirlo y retirarlo no dan nada, así que se
// puede con el token de una persona; aprobarlo es de otra persona y solo en la web.

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
)

type passRequestIn struct {
	Reason string `json:"reason"`
}

type passRequestJSON struct {
	ID        string    `json:"id"`
	WindowID  string    `json:"window_id"`
	User      string    `json:"user"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
	// FromOrg: la ventana es de toda la organización y el pase lo aprueba un dueño de ella.
	FromOrg bool `json:"from_org,omitempty"`
}

func (a *API) registerPassRequests() {
	a.handle("GET /api/v1/projects/{org}/{project}/freezes/pass-requests", a.need(a.passRequestList))
	a.handle("POST /api/v1/projects/{org}/{project}/freezes/{id}/pass-requests", a.need(a.passRequestCreate))
	a.handle("DELETE /api/v1/projects/{org}/{project}/freezes/pass-requests/{request}", a.need(a.passRequestDelete))
}

func init() {
	docs["GET "+projectGroup+"/freezes/pass-requests"] = opDoc{Tag: tTronco, Summary: "Pases pedidos sin decidir", Perm: authz.ProjectLand, Resp: Page[passRequestJSON]{}, Query: paged(),
		Desc: "Los propios; quien administra el proyecto ve todos."}
	docs["POST "+projectGroup+"/freezes/{id}/pass-requests"] = opDoc{Tag: tTronco, Summary: "Pedir un pase para una congelación", Perm: authz.ProjectLand, Body: passRequestIn{}, Resp: passRequestJSON{}, Status: 201,
		Desc: "Con el token de una persona que pueda meter cambios. Lo aprueba en la web otra persona que administra el proyecto (si la congelación es de la organización, un dueño). El pase vale una hora."}
	docs["DELETE "+projectGroup+"/freezes/pass-requests/{request}"] = opDoc{Tag: tTronco, Summary: "Retirar una petición de pase", Perm: authz.ProjectLand, NoContent: true,
		Desc: "La propia. Rechazar la de otra persona se hace en la web."}
}

// passTarget es el proyecto de la ruta si quien llama puede meter cambios en él.
func (a *API) passTarget(w http.ResponseWriter, r *http.Request, c caller) (store.Project, bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.freezeReady(w) {
		return p, false
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return p, false
	}
	return p, true
}

func passRequestOut(x congelacion.PassRequest) passRequestJSON {
	return passRequestJSON{ID: x.ID.String(), WindowID: x.Window.String(), User: x.Handle, Reason: x.Reason, CreatedAt: x.Created.UTC(), FromOrg: x.FromOrg}
}

func (a *API) passRequestList(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.passTarget(w, r, c)
	if !good {
		return
	}
	asked, err := a.freeze.Requests(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las peticiones.")
		return
	}
	admin := a.can(r.Context(), c, authz.ProjectSettings, p)
	out := []passRequestJSON{}
	for _, x := range asked {
		if admin || x.UserID == c.actor.ID {
			out = append(out, passRequestOut(x))
		}
	}
	key := func(v passRequestJSON) string {
		return v.CreatedAt.Format("2006-01-02T15:04:05.000000000Z") + "|" + v.ID
	}
	if pg, good := paginate(w, r, out, key, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) passRequestCreate(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.passTarget(w, r, c)
	if !good {
		return
	}
	window, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa ventana.")
		return
	}
	var in passRequestIn
	if !readJSON(w, r, &in) {
		return
	}
	x, err := a.freeze.RequestPass(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, window, in.Reason)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(passRequestOut(x))
}

func (a *API) passRequestDelete(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.passTarget(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("request"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa petición.")
		return
	}
	if err := a.freeze.RejectPass(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
