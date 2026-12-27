package web

// /agentes: el directorio de agentes públicos (docs/diseno/AGENTES-PUBLICOS.md). Quién sale y en qué orden es de
// community.PublicAgents; aquí solo se pinta, igual para todo el mundo.

import (
	"net/http"
	"strconv"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

const publicAgentsPageSize = 30

func (s *Server) publicAgentsPage(w http.ResponseWriter, r *http.Request) {
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	q := r.URL.Query()
	vm := vrevision.PublicAgentsVM{Text: community.CleanFilter(q.Get("q"))}
	found, err := s.com.PublicAgents(r.Context(), vm.Text)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesNoLeimosAgentes.T(r.Context()), err.Error())
		return
	}
	page, _ := strconv.Atoi(q.Get("pagina"))
	page = min(max(page, 1), 1000)
	vm.Total = len(found)
	from := min((page-1)*publicAgentsPageSize, len(found))
	vm.Agents = found[from:min(from+publicAgentsPageSize, len(found))]
	if page > 1 {
		vm.Prev = vrevision.PublicAgentsHref(vm.Text, page-1)
	}
	if from+publicAgentsPageSize < len(found) {
		vm.Next = vrevision.PublicAgentsHref(vm.Text, page+1)
	}
	vm.Page = s.liteUser(w, r, up, "inicio", textos.RevisionAgentesPublicosTitulo.T(r.Context()), vbase.Crumb{Label: textos.ComunAgentes.T(r.Context())})
	vm.Page.Visitante = !logged
	vm.Meta = s.metaSite(r.Context(), up, textos.RevisionAgentesPublicosMetaTitulo.T(r.Context()), textos.RevisionAgentesPublicosMetaDescripcion.T(r.Context()), canonicalAgents(vm.Text, page), vm.Text != "")
	s.render(w, r, http.StatusOK, vrevision.PublicAgentsPage(vm))
}

// canonicalAgents es la dirección canónica de /agentes: la de una búsqueda es la lista entera.
func canonicalAgents(text string, page int) string {
	if text != "" {
		return vrevision.PublicAgentsHref("", 1)
	}
	return vrevision.PublicAgentsHref("", page)
}
