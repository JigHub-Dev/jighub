package api

// Topes de abiertos a la vez para quien no es del proyecto. Se leen en `GET …/contributing` (participation); aquí solo se ponen,
// y los pone una persona que mantiene: un agente nunca, tenga el rol o el permiso que tenga.
//
//	PATCH /api/v1/projects/{org}/{project}/moderation/open-caps  {"issues": 3, "proposals": 2, "discussions": 0}

import (
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
)

const openCapsPath = "/moderation/open-caps"

// openCapsJSON son los topes (o cuántas tiene abiertas una cuenta). En un tope, 0 es «sin tope».
type openCapsJSON struct {
	Issues      int `json:"issues"`
	Proposals   int `json:"proposals"`
	Discussions int `json:"discussions"`
}

// openCapsIn cambia solo lo que se manda.
type openCapsIn struct {
	Issues      *int `json:"issues,omitempty"`
	Proposals   *int `json:"proposals,omitempty"`
	Discussions *int `json:"discussions,omitempty"`
}

func openCapsOut(c community.OpenCaps) openCapsJSON {
	return openCapsJSON{Issues: c.Issues, Proposals: c.Proposals, Discussions: c.Discussions}
}

func (a *API) registerOpenCaps() {
	a.handle("PATCH "+projectGroup+openCapsPath, a.need(a.openCapsSet))
	a.registerOrgOpenCaps() // moderacion_topes_org.go
}

func init() {
	docs["PATCH "+projectGroup+openCapsPath] = opDoc{Tag: tCommunity, Summary: "Poner los topes de abiertos a la vez", Perm: authz.ProjectSettings, Body: openCapsIn{}, Resp: openCapsJSON{},
		Desc: "Cuántos issues, propuestas y discusiones puede tener abiertos a la vez quien no tiene un rol en el proyecto (cuentan juntos la persona y sus agentes). 0 es sin tope; lo que no se manda no cambia. Solo una persona que mantiene el proyecto: a un agente se le contesta 403. Los topes vigentes se leen en `participation.open_caps` de `GET …/contributing`. Quien choca con uno recibe 409 `open_limit_reached` (en propuestas, 422 con el mismo mensaje)."}
}

// personModerates deja pasar a una persona que mantiene el proyecto, con un token que puede ajustarlo. Si no, ya contestó.
func (a *API) personModerates(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Poner límites y moderar es de personas. Un agente puede leerlos (contributing) y pedírselo a quien responde por él.")
		return false
	}
	return true
}

func (a *API) openCapsSet(w http.ResponseWriter, r *http.Request, c caller) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.personModerates(w, r, c) {
		return
	}
	if !a.can(ctx, c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in openCapsIn
	if !readJSON(w, r, &in) {
		return
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	caps, err := a.com.Com.OpenCapsOf(ctx, p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los topes.")
		return
	}
	for _, f := range []struct {
		in *int
		to *int
	}{{in.Issues, &caps.Issues}, {in.Proposals, &caps.Proposals}, {in.Discussions, &caps.Discussions}} {
		if f.in != nil {
			*f.to = *f.in
		}
	}
	if err := a.com.Com.SetOpenCaps(ctx, p, u, caps); err != nil {
		if community.IsUser(err) {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron guardar los topes.")
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.open_caps.set", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"issues": caps.Issues, "propuestas": caps.Proposals, "discusiones": caps.Discussions, "origen": "api"}}.By(c.actor))
	ok(w, openCapsOut(caps))
}
