package mcpsrv

// Marcar un proyecto como plantilla desde MCP. Lo decide /api/v1 (project.settings).

import (
	"context"
	"net/http"
)

type projectTemplateInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Template bool   `json:"template" jsonschema:"true: queda como plantilla; false: deja de serlo"`
}

func (s *session) setProjectTemplate(ctx context.Context, in projectTemplateInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	method, said := http.MethodPut, " queda como plantilla."
	if !in.Template {
		method, said = http.MethodDelete, " ya no es plantilla."
	}
	if err := s.call(ctx, method, base+"/template", nil, nil); err != nil {
		return "", err
	}
	return in.Project + said, nil
}
