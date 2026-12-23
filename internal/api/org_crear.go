package api

// Crear una organización por la API, con org.create marcado. Solo una persona; quién puede, el nombre, el cupo de
// organizaciones gratis y la auditoría son los de la web (accounts.CreateOrg).

import (
	"encoding/json"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const orgCreateRoute = "POST /api/v1/orgs"

type orgCreateIn struct {
	Slug string `json:"slug"`
	Name string `json:"name,omitempty"`
	// Private: sin decirlo, nace privada, como en la web.
	Private *bool `json:"private,omitempty"`
}

func (a *API) registerOrgCreate() {
	a.handle(orgCreateRoute, a.need(a.orgCreate))
}

func init() {
	crossOrg[orgCreateRoute] = "crear una organización: todavía no hay ninguna en la que fijar el contexto"
	docs[orgCreateRoute] = opDoc{Tag: tOrgs, Summary: "Crear una organización", Perm: authz.OrgCreate, Body: orgCreateIn{}, Resp: orgJSON{}, Status: 201,
		Desc: "Quedas como dueño. Nace privada salvo `private: false`. Pide `org.create` marcado en un token personal o en la sesión de `jh`; " +
			"un agente no puede. Si la instalación solo deja crearlas a quien la administra, contesta 403."}
}

func (a *API) orgCreate(w http.ResponseWriter, r *http.Request, c caller) {
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Una organización la crea una persona. Pídeselo a quien responde por ti.")
		return
	}
	if c.actor.Token == nil || !a.d.Authz.Can(r.Context(), c.actor, authz.OrgCreate, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.OrgCreate, "user", c.actor.Handle)
		return
	}
	var in orgCreateIn
	if !readBody(w, r, &in, bodyRules{max: 1 << 10}) || !a.accountsReady(w) {
		return
	}
	org, err := a.d.Accounts.CreateOrg(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, in.Slug, in.Name, in.Private == nil || *in.Private)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(orgJSON{ID: org.ID.String(), Slug: org.Slug, Name: org.Name, Role: string(authz.RoleOwner), CreatedAt: org.CreatedAt.Time,
		URL: strings.TrimRight(a.d.BaseURL, "/") + "/orgs/" + org.Slug})
}
