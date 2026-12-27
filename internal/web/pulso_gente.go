package web

// /{org}/{proyecto}/comunidad/gente: quién ayuda en el proyecto y con quién responde por cada agente. Las reglas de quién sale son
// de community.Contributors.

import (
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) peoplePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := vbase.PeopleVM{Ref: ref, Days: community.ContributorDays(r.URL.Query().Get("dias"))}
	from, to := community.ContributorWindow(vm.Days, time.Now())
	data, err := s.com.Contributors(ctx, actorOf(u), ref.Project, from, to)
	if err != nil {
		slog.ErrorContext(ctx, "quién contribuye", "proyecto", ref.Project.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.ComunidadGenteQuienNoLeido.T(ctx), textos.ComunidadGenteLecturaBaseFallo.T(ctx))
		return
	}
	vm.Data = data
	s.peopleCredits(ctx, &vm, u)
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.ComunidadGenteQuienContribuye.T(ctx), vbase.Crumb{Label: textos.ComunidadGenteComunidad.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.ComunidadGenteQuienContribuye.T(ctx)})
	s.render(w, r, http.StatusOK, vbase.PeoplePageView(vm))
}
