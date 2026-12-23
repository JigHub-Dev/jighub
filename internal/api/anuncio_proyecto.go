package api

// El anuncio de un proyecto (community/anuncio_de_proyecto.go). Lo lee quien puede leer el proyecto; publicarlo o quitarlo
// pide project.settings.

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

const projectAnnouncementPath = "/api/v1/projects/{org}/{project}/announcement"

type projectAnnouncementIn struct {
	Text string `json:"text"`
	Days int    `json:"days,omitempty"` // entre 1 y 30; 7 si no va
}

// projectAnnouncementJSON: sin anuncio, `text` va vacío y no hay fechas.
type projectAnnouncementJSON struct {
	Text   string     `json:"text"`
	Starts *time.Time `json:"starts_at,omitempty"`
	Ends   *time.Time `json:"ends_at,omitempty"`
}

func projectAnnouncementOut(n community.ProjectNotice) projectAnnouncementJSON {
	starts, ends := n.Starts.UTC(), n.Ends.UTC()
	return projectAnnouncementJSON{Text: n.Text, Starts: &starts, Ends: &ends}
}

func (a *API) registerProjectAnnouncement() {
	a.handle("GET "+projectAnnouncementPath, a.any(a.projectAnnouncement))
	a.handle("PUT "+projectAnnouncementPath, a.need(a.projectAnnouncementPut))
	a.handle("DELETE "+projectAnnouncementPath, a.need(a.projectAnnouncementDelete))
}

func init() {
	docs["GET "+projectGroup+"/announcement"] = opDoc{Tag: tProys, Summary: "El anuncio del proyecto", Public: true, Perm: authz.ProjectRead, Resp: projectAnnouncementJSON{},
		Desc: "La línea que sale arriba de las páginas del proyecto. Sin anuncio, `text` va vacío."}
	docs["PUT "+projectGroup+"/announcement"] = opDoc{Tag: tProys, Summary: "Publicar el anuncio del proyecto", Perm: authz.ProjectSettings, Body: projectAnnouncementIn{}, Resp: projectAnnouncementJSON{},
		Desc: "Una línea de 300 caracteres como mucho, de 1 a 30 días (7 sin decirlo). Sustituye al que hubiera. Lo ve quien puede leer el proyecto."}
	docs["DELETE "+projectGroup+"/announcement"] = opDoc{Tag: tProys, Summary: "Quitar el anuncio del proyecto", Perm: authz.ProjectSettings, NoContent: true}
}

func (a *API) projectAnnouncement(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, found, err := com.ProjectNotice(r.Context(), p.ID)
	switch {
	case err != nil:
		a.failCommunity(w, err)
	case !found:
		ok(w, projectAnnouncementJSON{})
	default:
		ok(w, projectAnnouncementOut(n))
	}
}

// projectAnnouncementWriter es el proyecto de la ruta para quien puede cambiar su anuncio; si no, ya respondió.
func (a *API) projectAnnouncementWriter(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, false
	}
	return org, p, true
}

func (a *API) projectAnnouncementPut(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, good := a.projectAnnouncementWriter(w, r, c)
	var in projectAnnouncementIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	n, err := com.SetProjectNotice(r.Context(), p.ID, in.Text, in.Days)
	if community.IsUser(err) {
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
		return
	}
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.ProjectAnnouncementSet, ResourceKind: "project", ResourceID: p.ID.String(),
		IP: c.ip, Detail: map[string]any{"anuncio": n.Text, "hasta": n.Ends.UTC().Format(time.RFC3339)}}.By(c.actor))
	ok(w, projectAnnouncementOut(n))
}

func (a *API) projectAnnouncementDelete(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, good := a.projectAnnouncementWriter(w, r, c)
	if !good {
		return
	}
	removed, err := com.ClearProjectNotice(r.Context(), p.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	if removed {
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.ProjectAnnouncementRemoved, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: c.ip}.By(c.actor))
	}
	w.WriteHeader(http.StatusNoContent)
}
