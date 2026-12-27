package mcpsrv

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type projectArchivedInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Archived bool   `json:"archived" jsonschema:"true archiva (solo lectura); false reabre"`
}

func registerProjectArchive(srv *mcp.Server, s *session) {
	add(srv, "set_project_archived", "Archivar o reabrir un proyecto", "Deja un proyecto en solo lectura o lo reabre. Úsala solo si te lo pidieron. Pide project.archive (la marca la persona); no sirve con autorización OAuth.", false, s.setProjectArchived)
}

func (s *session) setProjectArchived(ctx context.Context, in projectArchivedInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	method, now := http.MethodDelete, "reabierto"
	if in.Archived {
		method, now = http.MethodPut, "archivado"
	}
	var out struct {
		Org  string `json:"org"`
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}
	if err := s.call(ctx, method, path+"/archive", nil, &out); err != nil {
		return "", err
	}
	t := &text{}
	t.line(s.dice("%s/%s queda %s %s"), out.Org, out.Slug, now, out.URL)
	return t.finish(), nil
}
