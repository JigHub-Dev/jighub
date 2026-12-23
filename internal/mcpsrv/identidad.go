package mcpsrv

// El estado del SSO y de SCIM de una organización. Lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type identityStatusInput struct {
	Org string `json:"org" jsonschema:"organización"`
}

func registerIdentityStatus(srv *mcp.Server, s *session) {
	add(srv, "identity_status", "Estado del SSO y SCIM", "Estado de SSO y SCIM de una organización. Solo dueños, con org.security.read.", true, s.identityStatus)
}

func (s *session) identityStatus(ctx context.Context, in identityStatusInput) (string, error) {
	if in.Org == "" || in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	data, _, size, err := s.download(ctx, "/api/v1/orgs/"+url.PathEscape(in.Org)+"/identity", accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("el estado", accessCSVMax, "míralo en la web")
	}
	return string(data), nil
}
