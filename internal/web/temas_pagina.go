package web

// /temas: todos los temas de los proyectos públicos, con lo que se mueve (docs/diseno/QUE-SE-MUEVE.md).

import (
	"net/http"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

const topicsPageMax = 200

func (s *Server) topicsPage(w http.ResponseWriter, r *http.Request) {
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	found, err := s.com.TopicDirectory(r.Context(), topicsPageMax)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteTemasNoLeidos.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm := vcomunidad.TopicsVM{Topics: found, CanFollow: logged, Followed: map[string]bool{}}
	if logged {
		followed, err := s.com.FollowedTopics(r.Context(), u.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteTemasNoLeidos.T(r.Context()), idioma.Mensaje(r.Context(), err))
			return
		}
		for _, t := range followed {
			vm.Followed[t] = true
		}
	}
	vm.Page = s.liteUser(w, r, up, "inicio", textos.ComunidadGenteTemas.T(r.Context()), vbase.Crumb{Label: textos.ComunidadGenteTemas.T(r.Context())})
	vm.Page.Visitante = !logged
	vm.Meta = s.metaSite(r.Context(), up, textos.ComunidadGenteTemasEnJighub.T(r.Context()), textos.ComunidadGenteTemasMeta.T(r.Context()), "/temas", false)
	s.render(w, r, http.StatusOK, vcomunidad.TopicsPageView(vm))
}
