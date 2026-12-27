package api

// El aviso de una organización para sus miembros. Lo decide internal/accounts, lo mismo que la web; con un token, publicarlo
// o quitarlo pide org.announce marcado.

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const orgAnnouncementPath = "/api/v1/orgs/{org}/announcement"

type orgAnnouncementIn struct {
	Text string `json:"text"`
	Days int    `json:"days,omitempty"` // entre 1 y 30; 7 si no va
}

// orgAnnouncementJSON: sin aviso, `text` va vacío y no hay fechas.
type orgAnnouncementJSON struct {
	Text   string     `json:"text"`
	Starts *time.Time `json:"starts_at,omitempty"`
	Ends   *time.Time `json:"ends_at,omitempty"`
}

func orgAnnouncementOut(n accounts.OrgNotice) orgAnnouncementJSON {
	starts, ends := n.Starts.UTC(), n.Ends.UTC()
	return orgAnnouncementJSON{Text: n.Text, Starts: &starts, Ends: &ends}
}

func init() {
	const who = "Pide ser dueño. Un token o un agente, además, el permiso `org.announce` marcado."
	docs["GET "+orgAnnouncementPath] = opDoc{Tag: tOrgs, Summary: "El aviso de la organización para sus miembros", Perm: authz.OrgRead, Resp: orgAnnouncementJSON{},
		Desc: "Solo para miembros. Sin aviso, `text` va vacío."}
	docs["PUT "+orgAnnouncementPath] = opDoc{Tag: tOrgs, Summary: "Publicar el aviso de la organización", Perm: authz.OrgAnnounce, Body: orgAnnouncementIn{}, Resp: orgAnnouncementJSON{},
		Desc: who + " Sustituye al que hubiera."}
	docs["DELETE "+orgAnnouncementPath] = opDoc{Tag: tOrgs, Summary: "Quitar el aviso de la organización", Perm: authz.OrgAnnounce, NoContent: true, Desc: who}
}

func (a *API) registerOrgAnnouncement() {
	a.handle("GET "+orgAnnouncementPath, a.need(a.orgAnnouncement))
	a.handle("PUT "+orgAnnouncementPath, a.need(a.orgAnnouncementPut))
	a.handle("DELETE "+orgAnnouncementPath, a.need(a.orgAnnouncementDelete))
}

// announcementOrg es la organización de la ruta. A quien no puede verla ni publicar en ella se le dice que no existe.
func (a *API) announcementOrg(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if sinLeer(w, r, err) {
		return org, false
	}
	if err != nil || !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) && !a.d.Authz.Can(ctx, c.actor, authz.OrgAnnounce, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, false
	}
	return org, a.accountsReady(w)
}

func (a *API) orgAnnouncement(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.announcementOrg(w, r, c)
	if !good {
		return
	}
	n, found, err := a.d.Accounts.OrgNotice(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org)
	switch {
	case err != nil:
		a.failAccounts(w, err)
	case !found:
		ok(w, orgAnnouncementJSON{})
	default:
		ok(w, orgAnnouncementOut(n))
	}
}

func (a *API) orgAnnouncementPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.announcementOrg(w, r, c)
	var in orgAnnouncementIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	n, err := a.d.Accounts.SetOrgNotice(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, in.Text, in.Days)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, orgAnnouncementOut(n))
}

func (a *API) orgAnnouncementDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.announcementOrg(w, r, c)
	if !good {
		return
	}
	if err := a.d.Accounts.ClearOrgNotice(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
