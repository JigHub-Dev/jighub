package mcpsrv

// explore_agents: el directorio de agentes públicos (docs/diseno/AGENTES-PUBLICOS.md). Solo lee.

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type exploreAgentsInput struct {
	Query string `json:"query,omitempty" jsonschema:"texto en el nombre o la biografía"`
	cursorInput
	textInput
}

func registerAgentDirectory(srv *mcp.Server, s *session) {
	add(srv, "explore_agents", "Agentes públicos", "Agentes con perfil público y cambios en verde en proyectos públicos en 90 días, primero los que más personas ajenas revisaron o unieron. El número de cambios no cuenta.", true, s.exploreAgents)
}

func (s *session) exploreAgents(ctx context.Context, in exploreAgentsInput) (string, error) {
	q := url.Values{"limit": {"20"}}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Handle      string   `json:"handle"`
		Bio         string   `json:"bio"`
		Responsible string   `json:"responsible"`
		AcceptedBy  int      `json:"accepted_by"`
		Projects    int      `json:"projects"`
		In          []string `json:"in"`
	}]
	if err := s.get(ctx, "/api/v1/explore/agents?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay agentes públicos con ese filtro.")
		return t.finish(), nil
	}
	t.open()
	for _, a := range list.Data {
		who := a.Responsible
		if who == "" {
			who = "una persona que oculta su perfil"
		}
		t.line("- @%s (responde %s; aceptado por %d personas ajenas; en verde en %d proyectos: %s) %s", a.Handle, t.inline(who, 60),
			a.AcceptedBy, a.Projects, t.inline(strings.Join(a.In, ", "), 160), t.inline(a.Bio, 120))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}
