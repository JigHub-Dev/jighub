package web

// /temas: todos los temas de los proyectos públicos, con lo que se mueve (docs/diseno/QUE-SE-MUEVE.md).

import (
	"net/http"

	"jighub/internal/store"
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los temas", err.Error())
		return
	}
	vm := vcomunidad.TopicsVM{Topics: found, CanFollow: logged, Followed: map[string]bool{}}
	if logged {
		followed, err := s.com.FollowedTopics(r.Context(), u.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los temas", err.Error())
			return
		}
		for _, t := range followed {
			vm.Followed[t] = true
		}
	}
	vm.Page = s.liteUser(w, r, up, "inicio", "Temas", vbase.Crumb{Label: "Temas"})
	vm.Page.Visitante = !logged
	vm.Meta = s.metaSite(up, "Temas en jighub", "Los temas de los proyectos públicos y cuáles se mueven esta semana.", "/temas", false)
	s.render(w, r, http.StatusOK, vcomunidad.TopicsPageView(vm))
}
