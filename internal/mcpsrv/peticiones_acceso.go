package mcpsrv

// Pedir acceso a un proyecto. Lo decide /api/v1; se contesta en la web.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type accessRequestInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"en lugar de project: la organización en la que se pide entrar (sin role)"`
	Action  string `json:"action" jsonschema:"request, withdraw o list"`
	Role    string `json:"role,omitempty" jsonschema:"para request: reader, contributor o maintainer"`
	Note    string `json:"note,omitempty"`
}

func registerAccessRequests(srv *mcp.Server, s *session) {
	add(srv, "manage_access_request", "Peticiones de acceso", "Pide para tu persona un rol en un proyecto (o que renueven el que caduca) o entrar en una organización, lo retira o lista las peticiones. Solo si te lo pidieron; un agente no puede pedir.", false, s.accessRequest)
}

func (s *session) accessRequest(ctx context.Context, in accessRequestInput) (string, error) {
	var base string
	body := map[string]any{"note": in.Note}
	if in.Org != "" {
		if in.Project != "" || strings.ContainsAny(in.Org, "/?#%") || in.Org == "." || in.Org == ".." {
			return "", errors.New("pon «project» (org/proyecto) o «org» (su nombre corto), no los dos")
		}
		base = "/api/v1/orgs/" + url.PathEscape(in.Org)
	} else {
		var err error
		if base, err = projectPath(in.Project); err != nil {
			return "", err
		}
		body["role"] = in.Role
	}
	base += "/access-requests"
	switch in.Action {
	case "request":
		if err := s.call(ctx, http.MethodPost, base, body, nil); err != nil {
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
