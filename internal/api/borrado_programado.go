package api

// `…/projects/{org}/{project}/deletion`: ver y cancelar el borrado programado de un proyecto. Programarlo no está aquí: borrar
// lo decide una persona en la web (internal/onboarding/borrado_programado.go).

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const (
	deletionRoute       = "GET /api/v1/projects/{org}/{project}/deletion"
	cancelDeletionRoute = "DELETE /api/v1/projects/{org}/{project}/deletion"
)

type deletionJSON struct {
	Scheduled   bool       `json:"scheduled"`
	DeleteAt    *time.Time `json:"delete_at,omitempty"`
	RequestedAt *time.Time `json:"requested_at,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`
	Error       string     `json:"error,omitempty"`
}

func init() {
	docs[deletionRoute] = opDoc{Tag: tProys, Summary: "Ver si el proyecto tiene un borrado programado", Perm: authz.ProjectRead, Resp: deletionJSON{},
		Desc: "Con `scheduled: true` el proyecto está archivado y se borrará en `delete_at`."}
	docs[cancelDeletionRoute] = opDoc{Tag: tProys, Summary: "Cancelar el borrado programado", Perm: authz.ProjectArchive, Resp: deletionJSON{},
		Desc: "Deja el proyecto como estaba antes de programarlo. Pide `project.archive`. Programar un borrado solo se hace en la web."}
}

func (a *API) deletionRoutes() {
	a.handle(deletionRoute, a.need(a.projectDeletion))
	a.handle(cancelDeletionRoute, a.need(a.projectDeletion))
}

func (a *API) projectDeletion(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.templatesReady(w) {
		return
	}
	if r.Method == http.MethodDelete {
		if err := a.onb.CancelDelete(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p); err != nil {
			a.failTemplate(w, err)
			return
		}
		ok(w, deletionJSON{})
		return
	}
	d, err := a.onb.PendingDeletion(r.Context(), p)
	if err != nil {
		a.failTemplate(w, err)
		return
	}
	out := deletionJSON{}
	if d != nil {
		out = deletionJSON{Scheduled: true, DeleteAt: &d.DeleteAt, RequestedAt: &d.RequestedAt, RequestedBy: d.By, Error: d.Error}
	}
	ok(w, out)
}
