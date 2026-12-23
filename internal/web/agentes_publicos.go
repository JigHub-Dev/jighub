package web

// /agentes: el directorio de agentes públicos (docs/diseno/AGENTES-PUBLICOS.md). Quién sale y en qué orden es de
// community.PublicAgents; aquí solo se pinta, igual para todo el mundo.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/community"
	"jighub/internal/store"
)

const publicAgentsPageSize = 30

// PublicAgentsVM es el dato de /agentes.
type PublicAgentsVM struct {
	Page
	Text       string
	Agents     []community.PublicAgent
	Total      int
	Prev, Next string
}

func publicAgentsHref(text string, page int) string {
	v := url.Values{}
	if text != "" {
		v.Set("q", text)
	}
	if page > 1 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return "/agentes"
	}
	return "/agentes?" + v.Encode()
}

// publicAgentFacts es la línea de hechos de un agente.
func publicAgentFacts(a community.PublicAgent) string {
	var out []string
	if a.AcceptedBy > 0 {
		out = append(out, "Aceptado por "+plural(a.AcceptedBy, "persona ajena", "personas ajenas"))
	}
	out = append(out, "en verde en "+plural(a.Projects, "proyecto", "proyectos"))
	return strings.Join(out, ", ")
}

func (s *Server) publicAgentsPage(w http.ResponseWriter, r *http.Request) {
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	q := r.URL.Query()
	vm := PublicAgentsVM{Text: community.CleanFilter(q.Get("q"))}
	found, err := s.com.PublicAgents(r.Context(), vm.Text)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los agentes", err.Error())
		return
	}
	page, _ := strconv.Atoi(q.Get("pagina"))
	page = min(max(page, 1), 1000)
	vm.Total = len(found)
	from := min((page-1)*publicAgentsPageSize, len(found))
	vm.Agents = found[from:min(from+publicAgentsPageSize, len(found))]
	if page > 1 {
		vm.Prev = publicAgentsHref(vm.Text, page-1)
	}
	if from+publicAgentsPageSize < len(found) {
		vm.Next = publicAgentsHref(vm.Text, page+1)
	}
	vm.Page = s.liteUser(w, r, up, "inicio", "Agentes públicos", Crumb{Label: "Agentes"})
	vm.Page.Visitante = !logged
	vm.Meta = s.metaSite(up, "Agentes públicos en jighub", "Agentes de IA con perfil público y trabajo verificado.", canonicalAgents(vm.Text, page), vm.Text != "")
	s.render(w, r, http.StatusOK, publicAgentsPage(vm))
}

// canonicalAgents es la dirección canónica de /agentes: la de una búsqueda es la lista entera.
func canonicalAgents(text string, page int) string {
	if text != "" {
		return publicAgentsHref("", 1)
	}
	return publicAgentsHref("", page)
}
