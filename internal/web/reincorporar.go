package web

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/miembros/quitados", s.acct(s.orgFormerMembers))
		g.HandleFunc("POST /orgs/{org}/miembros/quitados/{uid}/devolver", s.acct(s.orgMemberRestore))
	})
}

func (s *Server) orgFormerMembers(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	rows, err := s.accounts.FormerMembers(r.Context(), c, org)
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, "")
		return
	}
	s.render(w, r, http.StatusOK, vbase.FormerMembersPage(vbase.FormerMembersVM{
		OrgVM: s.orgBase(w, r, u, c, org, role, "miembros", "Quitados hace poco"), Rows: rows, Days: accounts.FormerMemberDays}))
}

func (s *Server) orgMemberRestore(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	uid, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	// Devolver a una dueña es volver a darle el cargo: como al nombrarla, se confirma quién eres.
	if !s.requireConfirmed(w, r, u) {
		return
	}
	invited, err := s.accounts.RestoreMember(r.Context(), c, org, uid)
	msg := "Devuelto con el acceso que tenía."
	if err == nil {
		if target, gerr := s.q.GetUser(r.Context(), uid); gerr == nil {
			if n, pending := s.pendingNotice(r.Context(), u, org, nil, target.Handle); invited && pending {
				msg = "Invitación enviada: vuelve con el acceso que tenía cuando la acepte."
				s.evAccess(r.Context(), u, n.To, org.ID, n.Dest, n.Event)
			} else {
				s.evAccess(r.Context(), u, target.Handle, org.ID, "organizacion:"+org.ID.String(), notify.Event{Href: "/" + org.Slug,
					Title: "Te devolvieron a la organización @" + org.Slug, Body: "@" + u.Handle + " te devolvió el acceso que tenías."})
			}
		}
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros/quitados", err, msg)
}
