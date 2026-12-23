package vrevision

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
)

// PublicAgentsVM es el dato de /agentes.
type PublicAgentsVM struct {
	vbase.Page
	Text       string
	Agents     []community.PublicAgent
	Total      int
	Prev, Next string
}

func PublicAgentsHref(text string, page int) string {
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
		out = append(out, "Aceptado por "+vbase.Plural(a.AcceptedBy, "persona ajena", "personas ajenas"))
	}
	out = append(out, "en verde en "+vbase.Plural(a.Projects, "proyecto", "proyectos"))
	return strings.Join(out, ", ")
}
