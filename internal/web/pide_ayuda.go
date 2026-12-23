package web

// Proyectos que piden ayuda (/para-empezar/proyectos, community/pide_ayuda.go).

import (
	"net/http"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /para-empezar/proyectos", s.visitorTurn(http.HandlerFunc(s.askingPage)))
	})
}

// askingShown son los proyectos que enseña la página.
const askingShown = 100

func (s *Server) askingPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	vm := vbase.AskingVM{Logged: logged}
	vm.Page = s.liteUser(w, r, up, "inicio", "Proyectos que piden ayuda", vbase.Crumb{Label: "Para empezar", Href: vcomunidad.StartersPath}, vbase.Crumb{Label: "Piden ayuda"})
	q := community.AskingQuery{Language: community.CleanFilter(r.URL.Query().Get("lenguaje")), Limit: askingShown}
	if up != nil {
		root := community.Root(*up)
		q.Viewer = &root
		if vm.Everywhere = r.URL.Query().Get("donde") == "todo"; vm.Everywhere {
			visible, err := s.authz.VisibleProjects(ctx, actorOf(up))
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus proyectos", err.Error())
				return
			}
			for _, p := range visible {
				q.Readable = append(q.Readable, p.ID)
			}
		}
	}
	var err error
	if vm.Rows, vm.Total, err = s.com.AskingForHelp(ctx, q); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", err.Error())
		return
	}
	vm.Meta = s.metaSite(up, "Proyectos que piden ayuda en jighub", "Proyectos de jig que buscan quien les eche una mano.",
		vcomunidad.StartersPath+"/proyectos", vm.Everywhere || q.Language != "")
	s.render(w, r, http.StatusOK, vbase.AskingPageView(vm))
}
