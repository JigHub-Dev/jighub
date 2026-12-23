package mcpsrv

// Qué falta por configurar en la instalación: GET /api/v1/instance/setup.

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceSetupTools(srv *mcp.Server, s *session) {
	add(srv, "instance_setup", "Primeros pasos de la instalación", "Qué falta por configurar en la instalación y dónde. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceSetup)
}

type instanceSetupIn struct{}

func (s *session) instanceSetup(ctx context.Context, _ instanceSetupIn) (string, error) {
	var out struct {
		Done  int `json:"done"`
		Steps []struct {
			Title     string   `json:"title"`
			Done      bool     `json:"done"`
			Body      string   `json:"body"`
			Variables []string `json:"variables"`
			Path      string   `json:"path"`
		} `json:"steps"`
	}
	if err := s.get(ctx, "/api/v1/instance/setup", &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Hechos %d de %d.", out.Done, len(out.Steps))
	for _, x := range out.Steps {
		if x.Done {
			t.line("hecho: %s", x.Title)
			continue
		}
		t.line("FALTA: %s. %s Variables: %s. En la web: %s", x.Title, x.Body, strings.Join(x.Variables, ", "), x.Path)
	}
	return t.finish(), nil
}
