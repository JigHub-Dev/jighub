package api

// Enlaces de invitación por la API: crear (con usos y fecha), ver quién entró y anular. Aceptar es cosa de la persona, en la web.

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
)

type inviteLinkIn struct {
	Role  string `json:"role"`
	Note  string `json:"note,omitempty"`
	Uses  int    `json:"uses,omitempty"`
	Hours int    `json:"hours,omitempty"`
	// AccessUntil es el último día (AAAA-MM-DD, UTC) del acceso que da un enlace de proyecto.
	AccessUntil string `json:"access_until,omitempty"`
}

type inviteLinkNew struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Role      string    `json:"role"`
	Uses      int       `json:"uses"`
	ExpiresAt time.Time `json:"expires_at"`
	// AccessExpiresAt es cuándo caducará el acceso que da; no sale si no caduca.
	AccessExpiresAt *time.Time `json:"access_expires_at,omitempty"`
}

type inviteLinkJSON struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Note      string    `json:"note,omitempty"`
	State     string    `json:"state"` // active, used, revoked o expired
	Uses      int       `json:"uses"`
	Used      int       `json:"used"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedBy string    `json:"created_by"`
	Joined    []string  `json:"joined"`
	// AccessExpiresAt es cuándo caduca el acceso que da; no sale si no caduca.
	AccessExpiresAt *time.Time `json:"access_expires_at,omitempty"`
}

const (
	orgLinksRoute     = "/api/v1/orgs/{org}/invite-links"
	projectLinksRoute = "/api/v1/projects/{org}/{project}/invite-links"
)

func init() {
	const uses = "`role` es `reader`, `contributor` o `maintainer`, nunca dueño. `uses` de 1 a 100 (1 si falta) y `hours` de 1 a 720 (168 si falta). " +
		"La dirección solo se enseña ahora. Quien la abre necesita una cuenta y cumplir las reglas de la organización (dos pasos, SSO). "
	for _, s := range []struct {
		route string
		tag   string
		perm  authz.Action
		where string
	}{{orgLinksRoute, tOrgs, authz.OrgInvites, "a la organización"}, {projectLinksRoute, tProys, authz.ProjectInvites, "a un proyecto"}} {
		docs["POST "+s.route] = opDoc{Tag: s.tag, Summary: "Crear un enlace de invitación " + s.where, Perm: s.perm, Body: inviteLinkIn{}, Resp: inviteLinkNew{}, Status: 201,
			Desc: uses + "Solo en un proyecto, `access_until` (`AAAA-MM-DD`) hace que el acceso caduque al acabar ese día (UTC). " + "Lo crea una persona: un agente contesta 403, porque quien abra el enlace entra. Sí puede verlos y anularlos."}
		docs["GET "+s.route] = opDoc{Tag: s.tag, Summary: "Ver los enlaces de invitación " + s.where + " y quién entró", Perm: s.perm, Resp: []inviteLinkJSON{}}
		docs["DELETE "+s.route+"/{id}"] = opDoc{Tag: s.tag, Summary: "Anular un enlace de invitación " + s.where, Perm: s.perm, NoContent: true}
	}
}

// linkScope es la organización o el proyecto de la ruta. A quien no puede ver ninguno de los dos se le dice que no existe.
func (a *API) linkScope(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, *store.Project, bool) {
	if r.PathValue("project") != "" {
		org, p, _, good := a.projectFor(w, r, c)
		if !good || !a.accountsReady(w) || !a.linkToken(w, r, c, authz.ProjectInvites, "project", p.Slug) {
			return org, nil, false
		}
		return org, &p, true
	}
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return org, nil, false
	}
	if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) && !a.d.Authz.Can(ctx, c.actor, authz.OrgInvites, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, nil, false
	}
	return org, nil, a.accountsReady(w) && a.linkToken(w, r, c, authz.OrgInvites, "org", org.Slug)
}

// linkToken corta a quien no lleva la casilla en su token. El «no» lo daría igualmente accounts, pero pidiendo un rol que
// quizá ya se tiene; aquí dice qué falta marcar.
func (a *API) linkToken(w http.ResponseWriter, r *http.Request, c caller, act authz.Action, kind, id string) bool {
	if c.actor.Token.Carries(act) {
		return true
	}
	a.deny(w, r, c, act, kind, id)
	return false
}

func (a *API) inviteLinkCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.linkScope(w, r, c)
	var in inviteLinkIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	if in.Uses < 0 || in.Hours < 0 || in.Hours > 720 {
		d := campoerr.Dato{Field: "hours", Min: 1, Max: 720}
		if in.Uses < 0 {
			d = campoerr.Dato{Field: "uses", Min: 1, Max: accounts.MaxLinkUses}
		}
		failDetails(w, http.StatusBadRequest, "invalid", "`uses` va de 1 a 100 y `hours` de 1 a 720.", d)
		return
	}
	until, err := accounts.ParseAccessDate(in.AccessUntil)
	if err != nil {
		a.failAccounts(w, campoerr.Con(err, campoerr.Dato{Field: "access_until", Expected: expectedDay}))
		return
	}
	if until != nil && p == nil {
		failDetails(w, http.StatusBadRequest, "invalid", "`access_until` solo vale en los enlaces de un proyecto: ser miembro de la organización no caduca.",
			campoerr.Dato{Field: "access_until", Expected: "nada en un enlace de organización"})
		return
	}
	token, inv, err := a.d.Accounts.CreateLink(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, p,
		accounts.LinkSpec{Role: authz.Role(in.Role), Note: in.Note, Uses: in.Uses, TTL: time.Duration(in.Hours) * time.Hour, AccessUntil: until})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(inviteLinkNew{ID: inv.ID.String(), URL: strings.TrimRight(a.d.BaseURL, "/") + "/invitacion/" + token,
		Role: inv.Role, Uses: int(inv.MaxUses), ExpiresAt: inv.ExpiresAt.Time, AccessExpiresAt: until})
}

func (a *API) inviteLinkList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.linkScope(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Accounts.Links(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, p)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := make([]inviteLinkJSON, 0, len(rows))
	for _, i := range rows {
		state := "active"
		switch {
		case i.RevokedAt.Valid:
			state = "revoked"
		case i.UsedAt.Valid:
			state = "used"
		case !i.ExpiresAt.Time.After(time.Now()):
			state = "expired"
		}
		out = append(out, inviteLinkJSON{ID: i.ID.String(), Role: i.Role, Note: i.Note, State: state, Uses: int(i.MaxUses), Used: int(i.Uses),
			ExpiresAt: i.ExpiresAt.Time, CreatedBy: i.CreatedHandle, Joined: append([]string{}, i.Joined...)})
		if i.AccessExpiresAt.Valid {
			t := i.AccessExpiresAt.Time.UTC()
			out[len(out)-1].AccessExpiresAt = &t
		}
	}
	ok(w, out)
}

func (a *API) inviteLinkRevoke(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.linkScope(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "Esa invitación ya no está pendiente.")
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	if p != nil {
		err = a.d.Accounts.RevokeProjectLink(r.Context(), who, *p, id)
	} else {
		err = a.d.Accounts.RevokeInvitation(r.Context(), who, org, id)
	}
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
