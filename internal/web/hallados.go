package web

// Secretos tuyos a la vista (internal/tokens/hallados.go): las credenciales que todavía valen y cuyo secreto jighub vio escrito,
// con un botón para anular cada una. Anular no pide «confirma que eres tú», como las demás formas de cerrar.

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+vbase.ExposedPath, s.acct(s.exposedView))
		g.HandleFunc("POST "+vbase.ExposedPath+"/{id}/anular", s.acct(s.exposedRevoke))
	})
	vbase.AuditLabels[audit.CredentialRevokedByHolder] = "Anuló un secreto presentándolo"
	vbase.AuditLabels[audit.CredentialExposed] = "Se vio escrito un secreto"
	vbase.AuditLabels[audit.CredentialRevokedExposed] = "Anuló un secreto visto a la vista"
}

func (s *Server) exposedView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm := vbase.ExposedVM{Page: s.pageFor(w, r, u, "Secretos a la vista", "ajustes", vbase.Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, vbase.Crumb{Label: "Secretos a la vista"})}
	found, truncated, err := s.tokens.Exposed(r.Context(), c.Actor)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus secretos a la vista", err.Error())
		return
	}
	vm.Items, vm.Truncated = found, truncated
	noStore(w)
	s.render(w, r, http.StatusOK, vbase.ExposedPage(vm))
}

func (s *Server) exposedRevoke(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.finish(w, r, vbase.ExposedPath, tokens.ErrNoExposed, "")
		return
	}
	s.finish(w, r, vbase.ExposedPath, s.tokens.RevokeExposed(r.Context(), c.Actor, c.IP, id), "Anulado: ese secreto ya no vale.")
}
