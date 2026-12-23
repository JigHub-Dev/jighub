package mcpsrv

// Las insignias para el README y los feeds de un proyecto. Es GET …/badges, con sus permisos.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type outreachInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func registerOutreach(srv *mcp.Server, s *session) {
	add(srv, "project_badges", "Insignias y feeds", "Las insignias para el README de un proyecto público (verde, última versión, tareas para empezar) con el markdown para pegar, y las direcciones de sus feeds Atom.", true, s.projectBadges)
	add(srv, "published_badges", "Insignias publicadas", "Si las insignias de cobertura, propuestas abiertas y verde están publicadas, con su markdown. Pide project.land.", true, s.publishedBadges)
	add(srv, "retire_badge", "Retirar una insignia", "Deja de servir una insignia publicada (cobertura, propuestas o verde), o anula la clave de insignias (badge clave). Publicar y crear la clave es de una persona. Pide project.settings. Retírala solo si te lo pidieron.", false, s.retireBadge)
}

func (s *session) projectBadges(ctx context.Context, in outreachInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Public bool `json:"public"`
		Badges []struct {
			Title    string `json:"title"`
			Image    string `json:"image"`
			Markdown string `json:"markdown"`
		} `json:"badges"`
		Feeds []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"feeds"`
	}
	if err := s.get(ctx, base+"/badges", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if !d.Public {
		t.line("El proyecto no es público: no tiene insignias ni feeds sin cuenta.")
		return t.finish(), nil
	}
	t.line("Insignias (pega el markdown en el README):")
	for _, b := range d.Badges {
		t.line("- %s: %s", t.inline(b.Title, 200), b.Image)
		t.indented(b.Markdown, 600)
	}
	t.line("Feeds Atom:")
	for _, f := range d.Feeds {
		t.line("- %s: %s", f.Title, f.URL)
	}
	return t.finish(), nil
}
