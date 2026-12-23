package mcpsrv

// El resumen de cumplimiento de una organización. Lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type securitySummaryInput struct {
	Org string `json:"org" jsonschema:"organización"`
}

func registerSecuritySummary(srv *mcp.Server, s *session) {
	add(srv, "security_summary", "Resumen de seguridad", "Cuentas sin dos pasos, tokens sin recortar y agentes sin responsable. Solo dueños, con org.security.read.", true, s.securitySummary)
}

func (s *session) securitySummary(ctx context.Context, in securitySummaryInput) (string, error) {
	if in.Org == "" || in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	data, _, size, err := s.download(ctx, "/api/v1/orgs/"+url.PathEscape(in.Org)+"/security-summary", accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("el resumen", accessCSVMax, "míralo en la web")
	}
	return string(data), nil
}
