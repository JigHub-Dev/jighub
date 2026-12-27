package api

// Cambiar los equipos: crear, borrar, colgar de otro y poner o quitar gente. Lo decide internal/accounts, lo mismo que la web;
// con un token hace falta org.teams marcado.

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
)

type teamIn struct {
	Slug        string `json:"slug"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// teamEditIn: lo que no se manda se queda como está.
type teamEditIn struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Parent      *string `json:"parent,omitempty"` // el nombre corto del equipo padre; vacío lo quita
	// ReviewAssignment es el reparto de revisiones: method off, turno o carga, y a cuántas personas.
	ReviewAssignment *teamReviewJSON `json:"review_assignment,omitempty"`
}

// teamAskedJSON es lo que contesta sumar cuando no suma: la petición espera a una persona.
type teamAskedJSON struct {
	Status  string `json:"status"` // pending
	Message string `json:"message"`
}

const teamAskedMessage = "Pedido: entra cuando una persona lo acepte en la ficha del equipo."

const (
	teamsPath      = "/api/v1/orgs/{org}/teams"
	teamPath       = "/api/v1/orgs/{org}/teams/{team}"
	teamMemberPath = "/api/v1/orgs/{org}/teams/{team}/members/{handle}"
)

func init() {
	pathParamDocs["team"] = "Nombre corto del equipo."
	const who = "Pide ser mantenedor de la organización. Un token o un agente, además, el permiso `org.teams` marcado."
	docs["POST "+teamsPath] = opDoc{Tag: tOrgs, Summary: "Crear un equipo", Perm: authz.OrgTeams, Body: teamIn{}, Resp: teamJSON{}, Status: 201, Desc: who}
	docs["PATCH "+teamPath] = opDoc{Tag: tOrgs, Summary: "Cambiar un equipo", Perm: authz.OrgTeams, Body: teamEditIn{}, NoContent: true,
		Desc: who + " Nombre, descripción, equipo padre y reparto de revisiones; lo que no mandes se queda igual. El nombre corto no cambia. " +
			"Colgarlo de otro (`parent`) es solo de personas. El reparto (`review_assignment`: `method` `off`, `turno` o `carga` y " +
			"`count` de 1 a 10) lo puede cambiar también quien mantiene el equipo; no cambia quién puede revisar, aprobar ni unir."}
	docs["DELETE "+teamPath] = opDoc{Tag: tOrgs, Summary: "Borrar un equipo", Perm: authz.OrgTeams, NoContent: true,
		Desc: who + " Solo personas. Quita los accesos que el equipo daba y no se deshace."}
	docs["PUT "+teamMemberPath] = opDoc{Tag: tOrgs, Summary: "Sumar a un equipo, o pedirlo", Perm: authz.OrgTeams, NoContent: true, Accepted: teamAskedJSON{},
		Query: []Param{{Name: "ask", In: "query", Type: "boolean", Desc: "Solo pedirlo, aunque quien llama pueda sumar."}},
		Desc: who + " Quien entra tiene que ser de la organización, y hay que tener ya lo que el equipo da. " +
			"Un equipo da accesos: un agente no suma a nadie. A él, y con `ask=true` a cualquiera, se le contesta 202 " +
			"(`status`: `pending`) y queda una petición que acepta una persona."}
	docs["DELETE "+teamMemberPath] = opDoc{Tag: tOrgs, Summary: "Quitar de un equipo", Perm: authz.OrgTeams, NoContent: true,
		Desc: who + " Un agente solo quita a quien entró porque él lo pidió, y retira lo que pidió y sigue esperando. " +
			"Una persona puede quitarse a sí misma sin administrar equipos: con un token, con `org.leave` marcado."}
}

func (a *API) registerTeamWrites() {
	a.handle("POST "+teamsPath, a.need(a.teamCreate))
	a.handle("PATCH "+teamPath, a.need(a.teamEdit))
	a.handle("DELETE "+teamPath, a.need(a.teamDelete))
	a.handle("PUT "+teamMemberPath, a.need(a.teamMemberAdd))
	a.handle("DELETE "+teamMemberPath, a.need(a.teamMemberRemove))
}

// teamOrg es la organización de la ruta. A quien no puede verla ni gestionar sus equipos se le dice que no existe.
func (a *API) teamOrg(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return org, false
	}
	if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) && !a.d.Authz.Can(ctx, c.actor, authz.OrgTeams, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, false
	}
	return org, a.accountsReady(w)
}

// teamOfPath es el equipo de la ruta en su organización.
func (a *API) teamOfPath(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, uuid.UUID, bool) {
	org, good := a.teamOrg(w, r, c)
	if !good {
		return org, uuid.Nil, false
	}
	t, err := a.d.Q.GetTeamBySlug(r.Context(), store.GetTeamBySlugParams{OrgID: org.ID, Slug: r.PathValue("team")})
	if sinLeer(w, r, err) {
		return org, uuid.Nil, false
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese equipo.")
		return org, uuid.Nil, false
	}
	return org, t.ID, true
}

func (a *API) teamCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.teamOrg(w, r, c)
	var in teamIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	t, err := a.d.Accounts.CreateTeam(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, in.Slug, in.Name, in.Description)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(teamJSON{Slug: t.Slug, Name: t.Name, Description: t.Description,
		URL: strings.TrimRight(a.d.BaseURL, "/") + "/orgs/" + org.Slug + "/equipos/" + t.Slug})
}

func (a *API) teamEdit(w http.ResponseWriter, r *http.Request, c caller) {
	org, team, good := a.teamOfPath(w, r, c)
	var in teamEditIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	if in.Name == nil && in.Description == nil && in.Parent == nil && in.ReviewAssignment == nil {
		failDetails(w, http.StatusBadRequest, "invalid_request", "Manda `name`, `description`, `parent` o `review_assignment`.",
			campoerr.Dato{Field: "name", Expected: "name, description, parent o review_assignment"})
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	// El padre primero: es lo que se puede negar y lo que da accesos.
	if in.Parent != nil {
		var parent *uuid.UUID
		if slug := strings.TrimSpace(*in.Parent); slug != "" {
			p, err := a.d.Q.GetTeamBySlug(r.Context(), store.GetTeamBySlugParams{OrgID: org.ID, Slug: slug})
			if sinLeer(w, r, err) {
				return
			}
			if err != nil {
				fail(w, http.StatusNotFound, "not_found", "No existe ese equipo padre.")
				return
			}
			parent = &p.ID
		}
		if err := a.d.Accounts.SetTeamParent(r.Context(), who, org, team, parent); err != nil {
			a.failAccounts(w, err)
			return
		}
	}
	var err error
	if in.Name != nil || in.Description != nil {
		err = a.d.Accounts.EditTeam(r.Context(), who, org, team, in.Name, in.Description)
	}
	if rv := in.ReviewAssignment; err == nil && rv != nil {
		method := rv.Method
		switch method {
		case "off":
			method = ""
		case "":
			failDetails(w, http.StatusBadRequest, "invalid_request", "`review_assignment.method` es `off`, `turno` o `carga`.",
				campoerr.Dato{Field: "review_assignment.method", Allowed: []string{"off", "turno", "carga"}})
			return
		}
		err = a.d.Accounts.SetTeamReviewRule(r.Context(), who, org, team, method, rv.Count)
	}
	a.teamDone(w, err)
}

func (a *API) teamDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, team, good := a.teamOfPath(w, r, c)
	if !good {
		return
	}
	a.teamDone(w, a.d.Accounts.DeleteTeam(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, team))
}

func (a *API) teamMemberAdd(w http.ResponseWriter, r *http.Request, c caller) {
	org, team, good := a.teamOfPath(w, r, c)
	if !good {
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	if c.actor.IsHuman() && r.URL.Query().Get("ask") != "true" {
		a.teamDone(w, a.d.Accounts.AddTeamMember(r.Context(), who, org, team, r.PathValue("handle")))
		return
	}
	if err := a.d.Accounts.RequestTeamMember(r.Context(), who, org, team, r.PathValue("handle")); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(teamAskedJSON{Status: "pending", Message: teamAskedMessage})
}

func (a *API) teamMemberRemove(w http.ResponseWriter, r *http.Request, c caller) {
	org, team, good := a.teamOfPath(w, r, c)
	if !good {
		return
	}
	// Una cuenta que no existe contesta como una que no está: RemoveTeamMember, después de comprobar el permiso.
	id := uuid.Nil
	if u, err := a.d.Q.GetUserByHandle(r.Context(), strings.ToLower(r.PathValue("handle"))); err == nil {
		id = u.ID
	}
	a.teamDone(w, a.d.Accounts.RemoveTeamMember(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, team, id))
}

func (a *API) teamDone(w http.ResponseWriter, err error) {
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
