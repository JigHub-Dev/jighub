package mcpsrv

// El estado del SSO y de SCIM de una organización. Lo decide /api/v1.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type identityStatusInput struct {
	Org string `json:"org" jsonschema:"organización"`
}

func registerIdentityStatus(srv *mcp.Server, s *session) {
	add(srv, "identity_status", "Estado del SSO y SCIM", "Estado de SSO y SCIM de una organización. Solo dueños, con org.security.read.", true, s.identityStatus)
}

func (s *session) identityStatus(ctx context.Context, in identityStatusInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	data, _, size, err := s.download(ctx, base+"/identity", accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("el estado", accessCSVMax, "míralo en la web")
	}
	return string(data), nil
}
