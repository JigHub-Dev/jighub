package mcpsrv

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type projectVisibilityInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Visibility string `json:"visibility" jsonschema:"public, internal o private"`
}

func registerProjectVisibility(srv *mcp.Server, s *session) {
	add(srv, "set_project_visibility", "Cambiar la visibilidad de un proyecto", "Cambia quién puede ver un proyecto; publicar deja el código a la vista de cualquiera: úsala solo si te lo pidieron. Pide project.visibility (la marca la persona); no sirve con autorización OAuth.", false, s.setProjectVisibility)
}

func (s *session) setProjectVisibility(ctx context.Context, in projectVisibilityInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Org          string `json:"org"`
		Slug         string `json:"slug"`
		Visibility   string `json:"visibility"`
		URL          string `json:"url"`
		ClosingInJig bool   `json:"closing_in_jig"`
		ClosedInJig  bool   `json:"closed_in_jig"`
	}
	if err := s.call(ctx, http.MethodPut, path+"/visibility", map[string]any{"visibility": in.Visibility}, &out); err != nil {
		return "", err
	}
	t := &text{}
	t.line("%s/%s queda %s %s", out.Org, out.Slug, enclaro.Visibilidad(out.Visibility), out.URL)
	if out.ClosingInJig {
		t.line("En jig todavía se está cerrando; se reintenta solo.")
	}
	if out.ClosedInJig {
		t.line("En jig sigue cerrado: otra organización de esta instalación registró el mismo proyecto de jig y no lo tiene público.")
	}
	return t.finish(), nil
}
