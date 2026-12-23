package mcpsrv

// El estado de seguridad de un proyecto o de una organización (internal/api/vista_seguridad.go). Qué sale lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type securityOverviewInput struct {
	Project string `json:"project" jsonschema:"org/proyecto, o solo la organización para todos sus proyectos en los que puedes entrar cambios"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"solo con una organización: next_cursor de la respuesta anterior"`
	CSV     bool   `json:"csv,omitempty" jsonschema:"true: en CSV, y una organización entera sin paginar"`
}

func registerSecurityOverview(srv *mcp.Server, s *session) {
	add(srv, "security_overview", "Estado de seguridad del código",
		"Avisos de dependencias y hallazgos de seguridad abiertos, claves abiertas o retenidas y si hay SECURITY.md. Lo que no puedes ver va en null, no en cero. El detalle para atenderlo: dependencies, analysis_results con security=true y leaked_secrets; las licencias, dependencies con list=true.",
		true, s.securityOverview)
}

func (s *session) securityOverview(ctx context.Context, in securityOverviewInput) (string, error) {
	path, err := securityOverviewPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.CSV {
		q.Set("format", "csv")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, _, size, err := s.download(ctx, path, accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("el estado", accessCSVMax, "míralo en la web")
	}
	return string(data), nil
}

// securityOverviewPath es la ruta de la API para «org» o «org/proyecto».
func securityOverviewPath(project string) (string, error) {
	name := strings.Trim(strings.TrimSpace(project), "/")
	if strings.Contains(name, "/") {
		base, err := projectPath(name)
		return base + "/security-overview", err
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "?#%") {
		return "", errors.New("«project» es organización/proyecto o el nombre corto de la organización")
	}
	return "/api/v1/orgs/" + url.PathEscape(name) + "/security-overview", nil
}
