package mcpsrv

// Cuentas inactivas de la instalación: /api/v1/instance/inactive-accounts. Solo para la persona que la administra.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInactiveAccounts(srv *mcp.Server, s *session) {
	add(srv, "instance_inactive_accounts", "Cuentas inactivas", "Quién lleva tiempo sin actividad en la instalación y si se desactivan solas. Solo para la persona que la administra, con un token sin recortar.", true, s.inactiveAccountList)
	add(srv, "disable_inactive_accounts", "Desactivar cuentas inactivas", "Desactiva las cuentas sin actividad en days o más (no borra). Solo si te lo pidieron y tras mirar instance_inactive_accounts. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.disableInactiveAccounts)
	add(srv, "set_inactive_accounts_policy", "Desactivación automática de cuentas", "Desactiva solas las cuentas sin actividad en days (30 o más; 0 lo apaga). Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInactiveAccountsPolicy)
}

type inactiveListIn struct {
	Days int `json:"days,omitempty" jsonschema:"días sin actividad, 30 o más; sin él, los de la política o 90"`
}

type disableInactiveAccountsIn struct {
	Days    int      `json:"days" jsonschema:"días sin actividad, 30 o más"`
	Handles []string `json:"handles,omitempty" jsonschema:"solo estas cuentas"`
}

type inactivePolicySetIn struct {
	Days int `json:"days" jsonschema:"30 o más; 0 apaga la desactivación automática"`
}

type inactiveRow struct {
	Handle     string `json:"handle"`
	LastActive string `json:"last_active"`
	Kept       string `json:"kept"`
}

// inactiveRows es cuántas cuentas se enseñan de una vez.
const inactiveRows = 200

func (s *session) inactiveAccountList(ctx context.Context, in inactiveListIn) (string, error) {
	path := "/api/v1/instance/inactive-accounts"
	if in.Days > 0 {
		path += "?" + url.Values{"days": {strconv.Itoa(in.Days)}}.Encode()
	}
	var out struct {
		Days     int           `json:"days"`
		AutoDays int           `json:"auto_days"`
		Accounts []inactiveRow `json:"accounts"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Desactivación automática (días; 0 apagada): %d. Sin actividad en %d días o más: %d cuentas.", out.AutoDays, out.Days, len(out.Accounts))
	for i, c := range out.Accounts {
		if i == inactiveRows {
			t.line("… y %d más.", len(out.Accounts)-i)
			break
		}
		t.line("%s última actividad: %q se queda: %q", c.Handle, c.LastActive, c.Kept)
	}
	return t.finish(), nil
}

func (s *session) disableInactiveAccounts(ctx context.Context, in disableInactiveAccountsIn) (string, error) {
	var out struct {
		Disabled []string      `json:"disabled"`
		Kept     []inactiveRow `json:"kept"`
		Failed   []string      `json:"failed"`
	}
	body := map[string]any{"days": in.Days}
	if len(in.Handles) > 0 {
		body["handles"] = in.Handles
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/instance/inactive-accounts/disable", body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Desactivadas (%d): %s"), len(out.Disabled), strings.Join(out.Disabled, ", "))
	for _, c := range out.Kept {
		t.line(s.dice("Se queda %s: %s"), c.Handle, c.Kept)
	}
	for _, f := range out.Failed {
		t.line(s.dice("Sin desactivar %s"), f)
	}
	if len(out.Failed) > 0 && len(out.Disabled) == 0 {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}

func (s *session) setInactiveAccountsPolicy(ctx context.Context, in inactivePolicySetIn) (string, error) {
	var out struct {
		AutoDays int `json:"auto_days"`
	}
	if err := s.call(ctx, http.MethodPut, "/api/v1/instance/inactive-accounts/policy", map[string]int{"days": in.Days}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Desactivación automática (días; 0 apagada): %d"), out.AutoDays)
	return t.finish(), nil
}
