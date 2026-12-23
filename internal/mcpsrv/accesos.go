package mcpsrv

// Revisión de accesos de la instalación: GET /api/v1/instance/accounts. Solo para la persona que la administra.

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceAccounts(srv *mcp.Server, s *session) {
	add(srv, "instance_accounts", "Accesos de la instalación", "Cuentas de la instalación y con qué entran, sin correos ni nombres completos. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceAccounts)
}

type instanceAccountsIn struct {
	Admins       bool `json:"admins,omitempty" jsonschema:"solo quienes administran"`
	Without2FA   bool `json:"without_2fa,omitempty" jsonschema:"solo personas sin segundo paso"`
	InactiveDays int  `json:"inactive_days,omitempty" jsonschema:"solo quien lleva esos días sin actividad"`
}

func (s *session) instanceAccounts(ctx context.Context, in instanceAccountsIn) (string, error) {
	var out struct {
		Total     int  `json:"total"`
		Truncated bool `json:"truncated"`
		Accounts  []struct {
			Handle     string `json:"handle"`
			Kind       string `json:"kind"`
			Admin      bool   `json:"admin"`
			Disabled   bool   `json:"disabled"`
			TOTP       bool   `json:"totp"`
			Passkeys   int    `json:"passkeys"`
			Sessions   int    `json:"sessions"`
			Tokens     int    `json:"tokens"`
			LastActive string `json:"last_active"`
			Clients    []struct {
				Client  string `json:"client"`
				Version string `json:"version"`
				SeenAt  string `json:"seen_at"`
			} `json:"clients"`
		} `json:"accounts"`
	}
	q := url.Values{}
	if in.Admins {
		q.Set("admins", "true")
	}
	if in.Without2FA {
		q.Set("without_2fa", "true")
	}
	if in.InactiveDays > 0 {
		q.Set("inactive_days", strconv.Itoa(in.InactiveDays))
	}
	path := "/api/v1/instance/accounts"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%d cuentas", out.Total)
	for _, a := range out.Accounts {
		var clients []string
		for _, c := range a.Clients {
			clients = append(clients, fmt.Sprintf("%s %s (%.10s)", c.Client, cmp.Or(c.Version, "sin versión"), c.SeenAt))
		}
		t.line("%s (%s) administra=%t desactivada=%t código=%t passkeys=%d sesiones=%d tokens=%d última=%s clientes=%s", a.Handle, a.Kind, a.Admin, a.Disabled, a.TOTP, a.Passkeys, a.Sessions, a.Tokens, a.LastActive, cmp.Or(strings.Join(clients, ", "), "ninguno visto"))
	}
	if out.Truncated {
		t.line("Hay más: la web las baja todas en /admin/cuentas.csv.")
	}
	return t.finish(), nil
}
