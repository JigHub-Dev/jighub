package mcpsrv

// Pedir acceso a un proyecto. Lo decide /api/v1; se contesta en la web.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type accessRequestInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Action  string `json:"action" jsonschema:"request, withdraw o list"`
	Role    string `json:"role,omitempty" jsonschema:"para request: reader, contributor o maintainer"`
	Note    string `json:"note,omitempty"`
}

func registerAccessRequests(srv *mcp.Server, s *session) {
	add(srv, "manage_access_request", "Peticiones de acceso a un proyecto", "Pide para tu persona un rol en un proyecto, lo retira o lista las peticiones. Solo si te lo pidieron; un agente no puede pedir.", false, s.accessRequest)
}

func (s *session) accessRequest(ctx context.Context, in accessRequestInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/access-requests"
	switch in.Action {
	case "request":
		if err := s.call(ctx, http.MethodPost, base, map[string]any{"role": in.Role, "note": in.Note}, nil); err != nil {
			return "", err
		}
		return "Acceso pedido.", nil
	case "withdraw":
		if err := s.call(ctx, http.MethodDelete, base, nil, nil); err != nil {
			return "", err
		}
		return "Petición retirada.", nil
	case "list":
		var out json.RawMessage
		err := s.get(ctx, base, &out)
		return string(out), err
	}
	return "", errors.New("«action» es request, withdraw o list")
}
