package web

import (
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

func init() { auditLabels[audit.RunApproved] = "Aprobó que un runner pruebe cambios retenidos" }

// untestedReason dice en palabras por qué nadie está probando.
func untestedReason(reason string) string {
	switch reason {
	case "no_runner":
		return "no hay ningún runner conectado"
	case "no_matching_runner":
		return "ningún runner conectado tiene las etiquetas que pide el proyecto"
	case "needs_run_approval":
		return "esperan que alguien apruebe probarlos"
	}
	return reason
}

// approveRun aprueba probar hasta el @N que la persona tenía delante, nunca hasta lo que haya entrado después.
func (s *Server) approveRun(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectApprove, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, "No puedes aprobar esta prueba", "Hace falta poder aprobar cambios en el proyecto.")
		return
	}
	tx, err := strconv.ParseUint(r.FormValue("tx"), 10, 64)
	if err != nil || tx == 0 {
		s.fail(w, r, http.StatusBadRequest, "Falta el @N", "Vuelve a la pantalla de Verificación y apruébalo desde allí.")
		return
	}
	ctx, cancel := jigd.Uncut(ctx) // jig puede tomar la aprobación aunque se corte la petición, y tiene que constar
	defer cancel()
	signed := jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle}) // por red, el token es de quien aprueba
	if err := s.jd.RunApprove(signed, ref.Project.JigdProject, tx, u.Handle); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.RunApproved, ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
		Detail: map[string]any{"hasta": tx}}.By(actorOf(u)))
	s.cache.drop("status:"+jigKey(ref.Project), "verifyfull:"+jigKey(ref.Project))
	http.Redirect(w, r, ref.Base()+"/verificacion", http.StatusSeeOther)
}
