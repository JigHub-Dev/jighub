package mcpsrv

// Informe de soporte de la instalación: GET /api/v1/instance/support. Solo para la persona que la administra.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceSupport(srv *mcp.Server, s *session) {
	add(srv, "instance_support_report", "Informe de soporte", "Diagnóstico de la instalación, sin secretos ni datos personales. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceSupport)
}

type instanceSupportIn struct{}

func (s *session) instanceSupport(ctx context.Context, _ instanceSupportIn) (string, error) {
	var out struct {
		Report string `json:"report"`
	}
	if err := s.get(ctx, "/api/v1/instance/support", &out); err != nil {
		return "", err
	}
	return out.Report, nil
}
