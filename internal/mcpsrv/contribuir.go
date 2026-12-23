package mcpsrv

// «Cómo contribuir» en MCP: lo que un agente lee antes de proponer un cambio.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type contribInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	textInput
}

type contribFile struct {
	Key  string `json:"key"`
	Path string `json:"path"`
	From string `json:"from"`
	Text string `json:"text"`
}

func registerContributing(srv *mcp.Server, s *session) {
	add(srv, "contributing", "Cómo contribuir", "Antes de proponer un cambio en un proyecto: su guía, su política de agentes, las plantillas de propuesta y de discusión, y quién puede proponer.", true, s.contributing)
}

func (s *session) contributing(ctx context.Context, in contribInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var c struct {
		ProposalsWho          string        `json:"proposals_who"`
		RequiresAcceptedIssue bool          `json:"requires_accepted_issue"`
		Files                 []contribFile `json:"files"`
		Templates             []struct {
			Template, Name, About, Path, Body string
		} `json:"templates"`
		DiscussionTemplates []struct {
			Category, Path, Body string
		} `json:"discussion_templates"`
	}
	if err := s.get(ctx, base+"/contributing", &c); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s · quién puede proponer: %s", in.Project, c.ProposalsWho)
	if c.RequiresAcceptedIssue {
		t.line("Una propuesta necesita un issue aceptado.")
	}
	if len(c.Files) == 0 {
		t.line("El proyecto no tiene guía ni política de agentes.")
	}
	show := func(label string, f contribFile) {
		from := ""
		if f.From != "" {
			from = " (heredado de " + f.From + ")"
		}
		t.line("\n%s%s:", label, from)
		t.open()
		t.line("archivo: %s", t.inline(f.Path, 200))
		t.markdown(f.Text, 6000)
		t.close()
	}
	labels := map[string]string{"guia": "Guía para contribuir", "agentes": "Política de agentes", "conducta": "Código de conducta", "seguridad": "Seguridad", "soporte": "Soporte"}
	for _, f := range c.Files {
		show(labels[f.Key], f)
	}
	// Con varias, cada texto va más corto para que la respuesta quepa.
	limit := 6000
	if len(c.Templates) > 1 {
		limit = 1000
	}
	for _, tpl := range c.Templates {
		t.line("\nPlantilla de propuesta, template=%s:", oneLine(t.path(tpl.Template), 100))
		t.open()
		t.line("%s. %s", t.inline(tpl.Name, 120), t.inline(tpl.About, 300))
		t.line("archivo: %s", t.inline(tpl.Path, 200))
		t.markdown(tpl.Body, limit)
		t.close()
	}
	// Igual que arriba: con varias, cada una va más corta.
	limit = 6000
	if len(c.DiscussionTemplates) > 1 {
		limit = 1000
	}
	for _, tpl := range c.DiscussionTemplates {
		t.line("\nPlantilla de discusión, category=%s:", oneLine(t.path(tpl.Category), 100))
		t.open()
		t.line("archivo: %s", t.inline(tpl.Path, 200))
		t.markdown(tpl.Body, limit)
		t.close()
	}
	return t.finish(), nil
}
