package vrevision

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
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
func publicAgentFacts(ctx context.Context, a community.PublicAgent) string {
	var out []string
	if a.AcceptedBy > 0 {
		out = append(out, textos.RevisionAgentesPublicosAceptadoPor.T(ctx, a.AcceptedBy))
	}
	out = append(out, textos.RevisionAgentesPublicosVerdeEn.T(ctx, a.Projects))
	return strings.Join(out, ", ")
}
