package mcpsrv

// list_held_posts: lo que está en espera por ser de quien nunca había participado (internal/api/primeras.go). Solo
// lee: aprobar y rechazar es de personas. Todo lo decide /api/v1.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type firstContributionsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func registerFirstContributions(srv *mcp.Server, s *session) {
	add(srv, "list_held_posts", "Primeras contribuciones en espera", "Issues, discusiones, propuestas y comentarios en espera por ser de alguien nuevo. Aprueba una persona. Si escribiste algo y salió held_for_review, no lo repitas.", true, s.listFirstContributions)
}

func (s *session) listFirstContributions(ctx context.Context, in firstContributionsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var list struct {
		Enabled bool `json:"enabled"`
		FromOrg bool `json:"from_org"`
		Items   []struct {
			ID     string `json:"id"`
			Author struct {
				Handle string `json:"handle"`
			} `json:"author"`
			Where   string `json:"where"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			Changes []struct {
				Path string `json:"path"`
				Op   string `json:"op"`
				Diff string `json:"diff"`
			} `json:"changes"`
		} `json:"items"`
	}
	if err := s.get(ctx, base+"/held?state=pending", &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if !list.Enabled {
		t.line("Este proyecto no retiene las primeras contribuciones.")
	}
	if list.FromOrg {
		t.line("La retención la pone la organización, para todos sus proyectos.")
	}
	if len(list.Items) == 0 {
		t.line("No hay nada en espera.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Items {
		t.line("- %s de @%s, %s", x.ID, t.inline(x.Author.Handle, 80), t.inline(x.Where, 160))
		if x.Title != "" {
			t.line("  %s", t.inline(x.Title, 200))
		}
		t.line("  %s", t.inline(x.Body, 600))
		for _, c := range x.Changes {
			t.line("  %s %s: %s", t.inline(c.Op, 20), t.inline(c.Path, 200), t.inline(c.Diff, 600))
		}
	}
	t.close()
	return t.finish(), nil
}
