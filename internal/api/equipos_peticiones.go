package api

// Contestar las peticiones de entrar a un equipo (internal/accounts/equipos_peticiones.go). Lo decide el servicio, lo mismo que
// la web; con un token hace falta org.teams marcado. Pedir y anular son de la persona, en la web.

import (
	"net/http"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
)

const (
	teamJoinPath    = "/api/v1/orgs/{org}/teams/{team}/join-requests"
	teamJoinOnePath = teamJoinPath + "/{handle}"
)

type teamJoinJSON struct {
	Account     string    `json:"account"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
	// RequestedBy es quién la pidió para esa cuenta; vacío, la pidió ella.
	RequestedBy string `json:"requested_by,omitempty"`
}

type teamJoinDecisionIn struct {
	Accept *bool `json:"accept"`
}

func init() {
	const who = "Pide ser mantenedor de la organización o del equipo. Un token o un agente, además, el permiso `org.teams` marcado."
	docs["GET "+teamJoinPath] = opDoc{Tag: tOrgs, Summary: "Peticiones de entrar a un equipo", Perm: authz.OrgTeams, Resp: []teamJoinJSON{}, Desc: who}
	docs["POST "+teamJoinOnePath] = opDoc{Tag: tOrgs, Summary: "Contestar una petición de equipo", Perm: authz.OrgTeams, Body: teamJoinDecisionIn{}, NoContent: true,
		Desc: who + " `accept` dice si entra. Aceptar es cosa de una persona: un agente no acepta, y solo rechaza (retira) lo que pidió él."}
}

func (a *API) registerTeamJoins() {
	a.handle("GET "+teamJoinPath, a.need(a.teamJoinList))
	a.handle("POST "+teamJoinOnePath, a.need(a.teamJoinDecide))
}

func (a *API) teamJoinList(w http.ResponseWriter, r *http.Request, c caller) {
	org, team, good := a.teamOfPath(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Accounts.TeamJoinRequests(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, team)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := make([]teamJoinJSON, len(rows))
	for i, x := range rows {
		out[i] = teamJoinJSON{Account: x.Handle, DisplayName: x.DisplayName, CreatedAt: x.CreatedAt.Time.UTC(), RequestedBy: x.AskedBy}
	}
	ok(w, out)
}

func (a *API) teamJoinDecide(w http.ResponseWriter, r *http.Request, c caller) {
	org, team, good := a.teamOfPath(w, r, c)
	var in teamJoinDecisionIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	if in.Accept == nil {
		failDetails(w, http.StatusBadRequest, "invalid_request", "Manda `accept`.", campoerr.Dato{Field: "accept", Expected: "true o false"})
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	rows, err := a.d.Accounts.TeamJoinRequests(r.Context(), who, org, team)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	for _, x := range rows {
		if strings.EqualFold(x.Handle, r.PathValue("handle")) {
			_, err := a.d.Accounts.DecideTeamJoin(r.Context(), who, org, team, x.ID, *in.Accept)
			a.teamDone(w, err)
			return
		}
	}
	fail(w, http.StatusNotFound, "not_found", "Esa petición ya no está pendiente.")
}
