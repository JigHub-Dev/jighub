package web

// En la ficha de un equipo, darle un rol en varios proyectos a la vez o quitárselo (internal/accounts/equipos_proyectos_lote.go).

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/equipos/{team}/proyectos", s.acct(s.orgTeamProjects))
	})
}

func (s *Server) orgTeamProjects(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	back := "/orgs/" + org.Slug + "/equipos/" + t.Slug
	var ids []uuid.UUID
	for _, v := range r.PostForm["proyecto"] {
		if id, err := uuid.Parse(v); err == nil {
			ids = append(ids, id)
		}
	}
	// Sin elegir no se hace nada: un rol vacío no puede querer decir «quitar».
	choice := formVal(r, "rol")
	role, done := authz.Role(choice), textos.OrgCProyectosConRol.T(r.Context())
	switch choice {
	case "":
		s.finish(w, r, back, errString(textos.OrgCEligeQueHacer.T(r.Context())), "")
		return
	case "quitar":
		role, done = "", textos.OrgCProyectosSinAcceso.T(r.Context())
	}
	res, err := s.accounts.BulkTeamProjects(r.Context(), c, org, t.ID, ids, role)
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	msg, kind := bulkMessage(done, "", res), "ok"
	if len(res.Skipped) > 0 {
		kind = "aviso"
	}
	if role != "" && len(res.Done) > 0 {
		members, _ := s.q.ListTeamReachMembers(r.Context(), t.ID) // es un aviso: el acceso ya está dado
		var who []uuid.UUID
		for _, m := range members {
			who = append(who, m.ID)
		}
		msg += s.tokensInherit(r.Context(), nil, who...)
		fed, _ := s.q.ListProviderFedTeams(r.Context(), t.ID)
		for _, f := range fed {
			if f.ID != t.ID {
				msg += " " + textos.OrgCTambienLoHeredan.T(r.Context(), f.Name)
			}
		}
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, back, http.StatusSeeOther)
}
