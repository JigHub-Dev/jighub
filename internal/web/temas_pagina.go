package web

// /temas: todos los temas de los proyectos públicos, con lo que se mueve (docs/diseno/QUE-SE-MUEVE.md).

import (
	"net/http"

	"jighub/internal/community"
	"jighub/internal/store"
)

const topicsPageMax = 200

// TopicsVM es el dato de /temas.
type TopicsVM struct {
	Page
	Topics    []community.TopicInfo
	CanFollow bool
	Followed  map[string]bool
}

// topicFacts es la línea de un tema.
func topicFacts(t community.TopicInfo) string {
	out := plural(t.Projects, "proyecto", "proyectos") + " de " + plural(t.Organizations, "organización", "organizaciones")
	if t.Moving > 0 {
		out += ", " + plural(t.Moving, "se mueve", "se mueven") + " esta semana"
	}
	return out
}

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
	vm := TopicsVM{Topics: found, CanFollow: logged, Followed: map[string]bool{}}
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
	vm.Page = s.liteUser(w, r, up, "inicio", "Temas", Crumb{Label: "Temas"})
	vm.Page.Visitante = !logged
	vm.Meta = s.metaSite(up, "Temas en jighub", "Los temas de los proyectos públicos y cuáles se mueven esta semana.", "/temas", false)
	s.render(w, r, http.StatusOK, topicsPageView(vm))
}
