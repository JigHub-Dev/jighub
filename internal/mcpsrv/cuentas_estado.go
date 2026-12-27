package mcpsrv

// Desactivar y reactivar una cuenta: POST /api/v1/instance/accounts/{handle}/disable y …/enable.

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerAccountState(srv *mcp.Server, s *session) {
	add(srv, "set_account_disabled", "Desactivar o reactivar una cuenta", "disabled=true desactiva la cuenta (corta sesiones, tokens y máquinas; no borra); false la reactiva. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setAccountDisabled)
}

type accountDisabledIn struct {
	Handle   string `json:"handle" jsonschema:"nombre de la cuenta"`
	Disabled bool   `json:"disabled" jsonschema:"true desactiva, false reactiva"`
}

func (s *session) setAccountDisabled(ctx context.Context, in accountDisabledIn) (string, error) {
	what := "enable"
	if in.Disabled {
		what = "disable"
	}
	var out struct {
		Handle   string `json:"handle"`
		Disabled bool   `json:"disabled"`
	}
	path := "/api/v1/instance/accounts/" + url.PathEscape(strings.TrimPrefix(in.Handle, "@")) + "/" + what
	if err := s.call(ctx, http.MethodPost, path, nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("%s desactivada: %t"), out.Handle, out.Disabled)
	return t.finish(), nil
}
