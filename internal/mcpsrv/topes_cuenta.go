package mcpsrv

// Los topes propios de una cuenta: /api/v1/instance/accounts/{usuario}/limits. Se leen y se vuelven al de la instalación.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerAccountLimitTools(srv *mcp.Server, s *session) {
	add(srv, "instance_account_limits", "Topes de una cuenta", "El tope de espacio y de agentes de una cuenta de la instalación, y si tiene uno propio. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceAccountLimits)
	add(srv, "reset_instance_account_limit", "Volver al tope de la instalación", "Quita el tope propio de una cuenta (vuelve al de la instalación). Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.resetInstanceAccountLimit)
}

type instanceAccountLimitsIn struct {
	Handle string `json:"handle" jsonschema:"nombre de usuario"`
}

type resetInstanceAccountLimitIn struct {
	Handle string `json:"handle" jsonschema:"nombre de usuario"`
	Limit  string `json:"limit" jsonschema:"storage o agents"`
}

func (s *session) accountLimitsCall(ctx context.Context, method, handle, tail string) (string, error) {
	handle = strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if handle == "" || handle == "." || handle == ".." || strings.ContainsAny(handle, "/?#%") {
		return "", errors.New("«handle» es el nombre de usuario")
	}
	var out struct {
		Handle  string `json:"handle"`
		Storage struct {
			BaseMB  int64 `json:"base_mb"`
			GrantMB int64 `json:"grant_mb"`
		} `json:"storage"`
		Agents struct {
			Base   int `json:"base"`
			Grant  int `json:"grant"`
			Active int `json:"active"`
		} `json:"agents"`
	}
	if err := s.call(ctx, method, "/api/v1/instance/accounts/"+url.PathEscape(handle)+"/limits"+tail, nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("@%s. Espacio: instalación %d MB, propio %d MB. Agentes: %d activos, instalación %d, propio %d. (0 es sin tope o ninguno.)",
		out.Handle, out.Storage.BaseMB, out.Storage.GrantMB, out.Agents.Active, out.Agents.Base, out.Agents.Grant)
	return t.finish(), nil
}

func (s *session) instanceAccountLimits(ctx context.Context, in instanceAccountLimitsIn) (string, error) {
	return s.accountLimitsCall(ctx, http.MethodGet, in.Handle, "")
}

func (s *session) resetInstanceAccountLimit(ctx context.Context, in resetInstanceAccountLimitIn) (string, error) {
	if in.Limit != "storage" && in.Limit != "agents" {
		return "", errors.New("«limit» es storage o agents")
	}
	return s.accountLimitsCall(ctx, http.MethodDelete, in.Handle, "/"+in.Limit)
}
