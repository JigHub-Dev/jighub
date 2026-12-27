package web

// Retirar una versión publicada y volver a ofrecerla (releases/retirar.go).

import (
	"errors"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	avisoDeIssues("version-retirada", "ok", textos.EntregaCVerAvisoRetirada)
	avisoDeIssues("version-restaurada", "ok", textos.EntregaCVerAvisoRestaurada)
	vbase.AuditText("release.withdraw", textos.EntregaCVerAudRetiro)
	vbase.AuditText("release.restore", textos.EntregaCVerAudRestauro)
}

// relWithdraw retira o restaura (`POST /{org}/{proj}/versiones/{tag}/retirar`).
func (s *Server) relWithdraw(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	tag := r.PathValue("tag")
	restore := r.FormValue("restaurar") == "1"
	var err error
	if restore {
		_, err = s.rels.Restore(ctx, ref.Project, trunkActor(u), tag)
	} else {
		_, err = s.rels.Withdraw(ctx, ref.Project, trunkActor(u), tag, r.FormValue("motivo"))
	}
	switch {
	case releases.IsUserError(err) || releases.IsForbidden(err):
		status := http.StatusUnprocessableEntity
		if releases.IsForbidden(err) {
			status = http.StatusForbidden
		}
		s.relRender(w, r, ref, &u, textos.EntregaAMensaje(ctx, err), status)
		return
	case errors.Is(err, releases.ErrNotFound):
		s.notFound(w, r)
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaCVerNoSeGuardo.T(ctx), textos.EntregaCVerNoCambiamos.T(ctx))
		return
	}
	action, flash := "release.withdraw", "version-retirada"
	if restore {
		action, flash = "release.restore", "version-restaurada"
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"tag": tag, "proyecto": ref.Project.Slug}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	s.setFlash(w, flash)
	http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
}
