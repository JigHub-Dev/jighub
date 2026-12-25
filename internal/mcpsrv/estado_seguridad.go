package mcpsrv

// El resumen de cumplimiento de una organización. Lo decide /api/v1.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type securitySummaryInput struct {
	Org string `json:"org" jsonschema:"organización"`
}

func registerSecuritySummary(srv *mcp.Server, s *session) {
	add(srv, "security_summary", "Resumen de seguridad", "Cuentas sin dos pasos, tokens sin recortar y agentes sin responsable. Solo dueños, con org.security.read.", true, s.securitySummary)
}

func (s *session) securitySummary(ctx context.Context, in securitySummaryInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	data, _, size, err := s.download(ctx, base+"/security-summary", accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("el resumen", accessCSVMax, "míralo en la web")
	}
	return string(data), nil
}
