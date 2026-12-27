package mcpsrv

// Salir de un proyecto. Lo decide /api/v1: project.leave marcado y una persona.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type projectLeaveInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

func registerProjectLeave(srv *mcp.Server, s *session) {
	add(srv, "leave_project", "Salir de un proyecto", "Quita el acceso que tu cuenta (de persona) tiene a su nombre en un proyecto; para volver tiene que dártelo otra persona. Solo si te lo pidieron. Pide project.leave.", false, s.leaveProject)
}

func (s *session) leaveProject(ctx context.Context, in projectLeaveInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, base+"/membership", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Saliste de ") + in.Project + ".", nil
}
