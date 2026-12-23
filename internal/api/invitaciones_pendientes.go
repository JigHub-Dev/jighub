package api

// Las invitaciones por nombre a una organización que siguen sin contestar: verlas y anularlas. Invitar por nombre y aceptar son
// de la web.

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

type pendingInviteJSON struct {
	ID        string    `json:"id"`
	Handle    string    `json:"handle"`
	Kind      string    `json:"kind"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

const pendingInvitesPath = "/api/v1/orgs/{org}/invitations"

func init() {
	const who = "Pide ser dueño. Un token o un agente, además, el permiso `org.invites` marcado."
	docs["GET "+pendingInvitesPath] = opDoc{Tag: tOrgs, Summary: "Invitaciones sin contestar", Perm: authz.OrgInvites, Resp: []pendingInviteJSON{},
		Desc: who + " Son las invitaciones por nombre; los enlaces están en `…/invite-links`."}
	docs["DELETE "+pendingInvitesPath+"/{id}"] = opDoc{Tag: tOrgs, Summary: "Anular una invitación sin contestar", Perm: authz.OrgInvites,
		NoContent: true, Desc: who}
}

func (a *API) registerPendingInvites() {
	a.handle("GET "+pendingInvitesPath, a.need(a.pendingInvites))
	a.handle("DELETE "+pendingInvitesPath+"/{id}", a.need(a.pendingInviteRevoke))
}

func (a *API) pendingInvites(w http.ResponseWriter, r *http.Request, c caller) {
	org, _, good := a.linkScope(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Accounts.PendingInvites(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := make([]pendingInviteJSON, len(rows))
	for i, v := range rows {
		out[i] = pendingInviteJSON{ID: v.ID.String(), Handle: v.Handle, Kind: v.Kind, Role: v.Role, CreatedAt: v.CreatedAt.Time, ExpiresAt: v.ExpiresAt.Time}
	}
	ok(w, out)
}

func (a *API) pendingInviteRevoke(w http.ResponseWriter, r *http.Request, c caller) {
	org, _, good := a.linkScope(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", accounts.InviteGone)
		return
	}
	if err := a.d.Accounts.RevokeMemberInvite(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
