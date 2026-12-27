package web

// Secretos tuyos a la vista (internal/tokens/hallados.go): las credenciales que todavía valen y cuyo secreto jighub vio escrito,
// con un botón para anular cada una. Anular no pide «confirma que eres tú», como las demás formas de cerrar.

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+vbase.ExposedPath, s.acct(s.exposedView))
		g.HandleFunc("POST "+vbase.ExposedPath+"/{id}/anular", s.acct(s.exposedRevoke))
	})
	vbase.AuditLabels[audit.CredentialRevokedByHolder] = textos.ProyectoVariosAudSecretoPresentado.En(idioma.ES)
	vbase.AuditLabels[audit.CredentialExposed] = textos.ProyectoVariosAudSecretoVisto.En(idioma.ES)
	vbase.AuditLabels[audit.CredentialRevokedExposed] = textos.ProyectoVariosAudSecretoRevocado.En(idioma.ES)
}

func (s *Server) exposedView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm := vbase.ExposedVM{Page: s.pageFor(w, r, u, textos.ProyectoVariosSecretosALaVista.T(r.Context()), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(r.Context()), Href: "/ajustes/perfil"}, vbase.Crumb{Label: textos.ProyectoVariosSecretosALaVista.T(r.Context())})}
	found, truncated, err := s.tokens.Exposed(r.Context(), c.Actor)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosNoLeerSecretos.T(r.Context()), err.Error())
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
	s.finish(w, r, vbase.ExposedPath, s.tokens.RevokeExposed(r.Context(), c.Actor, c.IP, id), textos.ProyectoVariosSecretoAnulado.T(r.Context()))
}
