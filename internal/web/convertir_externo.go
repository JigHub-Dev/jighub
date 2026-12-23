package web

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.MemberToOutside] = "Convirtió a un miembro en colaborador externo"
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
	msg := "Ahora es colaborador externo y conserva su acceso a " + strconv.Itoa(n) + " proyectos."
	if n == 1 {
		msg = "Ahora es colaborador externo y conserva su acceso a 1 proyecto."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, msg)
}
