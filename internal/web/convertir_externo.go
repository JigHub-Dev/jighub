package web

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.MemberToOutside] = textos.ProyectoAjustesAuditAExterno.En(idioma.ES)
}

func (s *Server) orgMemberToOutside(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	uid, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	n, err := s.accounts.ConvertToOutside(r.Context(), c, org, uid)
	msg := textos.ProyectoAjustesExtAhoraExterno.T(r.Context(), n)
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, msg)
}
