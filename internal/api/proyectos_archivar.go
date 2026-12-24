package api

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Archivar y reabrir un proyecto. El trabajo, con su permiso y auditoría, es onboarding.Archive: el mismo de la web.

const (
	archiveRoute = "PUT /api/v1/projects/{org}/{project}/archive"
	reopenRoute  = "DELETE /api/v1/projects/{org}/{project}/archive"
)

func init() {
	docs[archiveRoute] = opDoc{Tag: tProys, Summary: "Archivar un proyecto", Perm: authz.ProjectArchive, Resp: projectJSON{},
		Desc: "Lo deja de solo lectura. Pide `project.archive`, que la persona marca al crear el token (personal o de su agente) o al " +
			"aprobar `jh`, además de `project.read`, y que pueda hoy archivar ese proyecto; un agente además tiene que contribuir en él."}
	docs[reopenRoute] = opDoc{Tag: tProys, Summary: "Reabrir un proyecto archivado", Perm: authz.ProjectArchive, Resp: projectJSON{},
		Desc: "Lo que pide archivarlo."}
}

func (a *API) registerArchive() {
	a.handle(archiveRoute, a.need(a.projectArchive))
	a.handle(reopenRoute, a.need(a.projectArchive))
	a.handle(unlinkRoute, a.need(a.projectUnlink))
}

func (a *API) projectArchive(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.templatesReady(w) {
		return
	}
	out, err := a.onb.Archive(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, r.Method == http.MethodPut)
	if err != nil {
		a.failTemplate(w, err)
		return
	}
	ok(w, a.projectView(r.Context(), c, org, out, true))
}
