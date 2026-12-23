package mcpsrv

// Cómo citar un proyecto (CITATION.cff), desde MCP. Todo lo decide /api/v1.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type citationInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func registerCitationTool(srv *mcp.Server, s *session) {
	add(srv, "project_citation", "Cómo citar un proyecto", "La cita en texto y BibTeX de un proyecto, a partir del CITATION.cff de su raíz. Falla si no lo tiene. No cambia nada.", true, s.projectCitation)
}

func (s *session) projectCitation(ctx context.Context, in citationInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v struct {
		Text   string `json:"text"`
		BibTeX string `json:"bibtex"`
	}
	if err := s.get(ctx, base+"/citation", &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.open()
	t.line("%s", t.inline(v.Text, 1000))
	t.markdown(v.BibTeX, 4000)
	t.close()
	return t.finish(), nil
}
