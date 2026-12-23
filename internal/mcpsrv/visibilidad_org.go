package mcpsrv

// Hacer pública o privada una organización desde MCP. Todo lo decide /api/v1: org.visibility marcado y ser dueño.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgVisibilityInput struct {
	Org     string `json:"org" jsonschema:"la organización"`
	Private bool   `json:"private" jsonschema:"true la hace privada, false pública"`
}

func registerOrgVisibility(srv *mcp.Server, s *session) {
	add(srv, "set_org_visibility", "Hacer pública o privada una organización", "Cambia quién ve la organización. Solo si te lo pidieron. Pide org.visibility y ser dueño.", false, s.setOrgVisibility)
}

func (s *session) setOrgVisibility(ctx context.Context, in orgVisibilityInput) (string, error) {
	if in.Org == "" || in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	var v struct {
		Private  bool     `json:"private"`
		Blockers []string `json:"blockers"`
	}
	if err := s.call(ctx, http.MethodPut, "/api/v1/orgs/"+url.PathEscape(in.Org)+"/visibility", map[string]any{"private": in.Private}, &v); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	switch {
	case len(v.Blockers) > 0:
		t.line("No se ha cambiado nada. Antes hay que resolver:")
		t.open()
		for _, b := range v.Blockers {
			t.line("%s", t.inline(b, 200))
		}
		t.close()
	case v.Private:
		t.line("La organización ahora es privada.")
	default:
		t.line("La organización ahora es pública.")
	}
	return t.finish(), nil
}
