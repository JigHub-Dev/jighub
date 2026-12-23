package mcpsrv

// Último uso de los tokens de SCIM y los secretos de aplicación (GET /api/v1/user/credential-uses).

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noCredentialUsesInput struct{}

func registerCredentialUses(srv *mcp.Server, s *session) {
	add(srv, "my_credential_uses", "Último uso de SCIM y secretos", "Tokens de SCIM y secretos de aplicación de la cuenta y de las organizaciones que posee, con cuándo y desde qué IP se usaron por última vez. Lo demás (sesiones, tokens, aplicaciones autorizadas) está en my_sessions. Una persona necesita account.sessions.", true, s.credentialUses)
}

func (s *session) credentialUses(ctx context.Context, _ noCredentialUsesInput) (string, error) {
	var out json.RawMessage
	if err := s.get(ctx, "/api/v1/user/credential-uses", &out); err != nil {
		return "", err
	}
	return string(out), nil
}
