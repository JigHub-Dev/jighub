package mcpsrv

// Enseñar una organización en el perfil propio desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgOnProfileInput struct {
	Org       string `json:"org" jsonschema:"organización (nombre corto)"`
	OnProfile bool   `json:"on_profile" jsonschema:"true: sale en tu perfil; false: deja de salir"`
}

func registerOrgOnProfile(srv *mcp.Server, s *session) {
	add(srv, "set_org_on_profile", "Enseñar o no una organización en tu perfil", "Pone o quita de tu perfil una organización de la que eres miembro. Necesita el permiso user.profile.", false, s.setOrgOnProfile)
}

func (s *session) setOrgOnProfile(ctx context.Context, in orgOnProfileInput) (string, error) {
	org := strings.TrimSpace(in.Org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	if err := s.call(ctx, http.MethodPut, "/api/v1/orgs/"+url.PathEscape(org)+"/on-profile", map[string]any{"on_profile": in.OnProfile}, nil); err != nil {
		return "", err
	}
	if in.OnProfile {
		return org + " sale ahora en tu perfil.", nil
	}
	return org + " ya no sale en tu perfil.", nil
}
