package mcpsrv

// Los accesos que alcanzan una organización. Lo decide /api/v1.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgTokenAccessInput struct {
	Org     string `json:"org" jsonschema:"organización (nombre corto)"`
	Account string `json:"account,omitempty" jsonschema:"solo los de esa cuenta"`
	Kind    string `json:"kind,omitempty" jsonschema:"person o agent; sin él, los dos"`
	Pending bool   `json:"pending,omitempty" jsonschema:"solo los que esperan aprobación (aprobarlos es de una persona)"`
}

type removeOrgTokenAccessInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
	ID  string `json:"id" jsonschema:"el id que da org_token_access"`
}

func registerOrgTokenAccess(srv *mcp.Server, s *session) {
	add(srv, "org_token_access", "Accesos que alcanzan la organización", "Tokens, sesiones de aplicación y políticas de CI vivos, de personas y agentes, que alcanzan una organización. Solo sus dueños; el token necesita org.access.review marcado.", true, s.orgTokenAccess)
	add(srv, "remove_org_token_access", "Quitar un acceso a la organización", "Quita a un acceso de org_token_access el acceso a la organización. No se deshace y lo hace una persona: enséñale a tu responsable cuál antes de pedirlo. Lo que jig ya tenía no se corta por organización: a un agente se le cortan en segundos todas sus credenciales de jig (con lo que le quede saca otras) y a una persona le caducan solas en 5 minutos como mucho.", false, s.removeOrgTokenAccess)
}

func orgTokenAccessPath(org string) (string, error) {
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	return "/api/v1/orgs/" + url.PathEscape(org) + "/token-access", nil
}

func (s *session) orgTokenAccess(ctx context.Context, in orgTokenAccessInput) (string, error) {
	path, err := orgTokenAccessPath(in.Org)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Account != "" {
		q.Set("account", in.Account)
	}
	if in.Kind != "" {
		q.Set("kind", in.Kind)
	}
	if in.Pending {
		q.Set("pending", "true")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out json.RawMessage
	err = s.get(ctx, path, &out)
	return string(out), err
}

func (s *session) removeOrgTokenAccess(ctx context.Context, in removeOrgTokenAccessInput) (string, error) {
	path, err := orgTokenAccessPath(in.Org)
	if err != nil {
		return "", err
	}
	if in.ID == "" || strings.ContainsAny(in.ID, "/?#%.") {
		return "", errors.New("«id» es el que da org_token_access")
	}
	if err := s.call(ctx, http.MethodDelete, path+"/"+url.PathEscape(in.ID), nil, nil); err != nil {
		return "", err
	}
	return "Quitado: ese acceso ya no entra en la organización.", nil
}
