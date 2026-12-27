package mcpsrv

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type renameProjectInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Name    string `json:"name" jsonschema:"nombre nuevo en la dirección"`
}

func registerProjectRename(srv *mcp.Server, s *session) {
	add(srv, "rename_project", "Cambiar la dirección de un proyecto", "Cambia la dirección del proyecto (la de antes redirige). Úsala solo si te lo pidieron. Pide project.rename (la marca la persona); no sirve con autorización OAuth.", false, s.renameProject)
}

func (s *session) renameProject(ctx context.Context, in renameProjectInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Org  string `json:"org"`
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}
	if err := s.call(ctx, http.MethodPut, path+"/slug", map[string]any{"slug": in.Name}, &out); err != nil {
		return "", err
	}
	t := &text{}
	t.line(s.dice("El proyecto ahora está en %s/%s %s"), out.Org, out.Slug, out.URL)
	return t.finish(), nil
}
