package mcpsrv

// Proyectos que piden ayuda, desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type askingInput struct {
	Language string `json:"language,omitempty" jsonschema:"lenguaje, por ejemplo Go"`
	All      bool   `json:"all,omitempty" jsonschema:"true: además de lo público, los internos y privados que puedes leer"`
	cursorInput
	textInput
}

func registerAskingTools(srv *mcp.Server, s *session) {
	add(srv, "find_help_wanted", "Proyectos que piden ayuda", "Proyectos que marcaron que buscan ayuda, con sus tareas libres para empezar. Para ofrecerte, offer_help; solo si tu responsable te lo pidió.", true, s.helpWantedProjects)
}

func (s *session) helpWantedProjects(ctx context.Context, in askingInput) (string, error) {
	q := url.Values{"limit": {"20"}}
	if in.Language != "" {
		q.Set("lenguaje", in.Language)
	}
	if in.All {
		q.Set("donde", "todo")
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Org         string `json:"org"`
		Project     string `json:"project"`
		Description string `json:"description"`
		Tasks       int    `json:"tasks"`
		Offered     bool   `json:"offered"`
	}]
	if err := s.get(ctx, "/api/v1/starters/projects?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("Ningún proyecto pide ayuda con ese filtro.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		mine := ""
		if x.Offered {
			mine = ", ya te ofreciste"
		}
		t.line("- %s/%s (tareas libres: %d%s) %s", x.Org, x.Project, x.Tasks, mine, t.inline(x.Description, 200))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}
