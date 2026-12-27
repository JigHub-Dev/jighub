package web

// Proyectos que piden ayuda (/para-empezar/proyectos, community/pide_ayuda.go).

import (
	"net/http"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	vm.Page = s.liteUser(w, r, up, "inicio", textos.EnjambrePartePidenAyuda.T(ctx), vbase.Crumb{Label: textos.EnjambreParteParaEmpezar.T(ctx), Href: vcomunidad.StartersPath}, vbase.Crumb{Label: textos.EnjambrePartePidenAyudaMiga.T(ctx)})
	q := community.AskingQuery{Language: community.CleanFilter(r.URL.Query().Get("lenguaje")), Limit: askingShown}
	if up != nil {
		root := community.Root(*up)
		q.Viewer = &root
		if vm.Everywhere = r.URL.Query().Get("donde") == "todo"; vm.Everywhere {
			visible, err := s.authz.VisibleProjects(ctx, actorOf(up))
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoLeimosTusProyectos.T(ctx), err.Error())
				return
			}
			for _, p := range visible {
				q.Readable = append(q.Readable, p.ID)
			}
		}
	}
	var err error
	if vm.Rows, vm.Total, err = s.com.AskingForHelp(ctx, q); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoLeimosProyectos.T(ctx), err.Error())
		return
	}
	vm.Meta = s.metaSite(ctx, up, textos.EnjambrePartePidenAyudaMeta.T(ctx), textos.EnjambrePartePidenAyudaMetaDesc.T(ctx),
		vcomunidad.StartersPath+"/proyectos", vm.Everywhere || q.Language != "")
	s.render(w, r, http.StatusOK, vbase.AskingPageView(vm))
}
