package mcpsrv

// Revisión periódica de accesos: lo que lleva tiempo sin usarse y retirarlo. Lo decide /api/v1.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type accessReviewInput struct {
	Org  string `json:"org" jsonschema:"organización (nombre corto)"`
	Days int    `json:"days,omitempty" jsonschema:"días sin uso, de 30 a 365 (90 si no va)"`
}

type retireAccessInput struct {
	Org     string   `json:"org" jsonschema:"organización (nombre corto)"`
	Keys    []string `json:"keys" jsonschema:"las claves (key) que da access_review"`
	Days    int      `json:"days,omitempty" jsonschema:"el mismo plazo con el que se pidió la lista"`
	Confirm bool     `json:"confirm,omitempty" jsonschema:"sin él solo dice qué se retiraría"`
}

type accessReminderInput struct {
	Org    string `json:"org" jsonschema:"organización (nombre corto)"`
	Remind bool   `json:"remind" jsonschema:"true lo enciende, false lo apaga"`
}

func registerAccessReview(srv *mcp.Server, s *session) {
	add(srv, "access_review", "Accesos sin usar", "Cuentas y credenciales de una organización que llevan tiempo sin usarse, con su último uso anotado. Solo sus dueños; el token necesita org.access.review marcado.", true, s.accessReview)
	add(srv, "retire_unused_access", "Retirar accesos sin usar", "Retira lo que da access_review. Sin confirm solo dice qué quitaría: enséñalo a tu responsable. Las credenciales las retira una persona.", false, s.retireUnusedAccess)
	add(srv, "set_access_review_reminder", "Recordatorio de revisar accesos", "Enciende o apaga el aviso trimestral a los dueños para revisar los accesos. Apagarlo es de una persona: un agente solo lo enciende.", false, s.setAccessReviewReminder)
}

func accessReviewPath(org string) (string, error) {
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	return "/api/v1/orgs/" + url.PathEscape(org) + "/access-review", nil
}

func (s *session) accessReview(ctx context.Context, in accessReviewInput) (string, error) {
	path, err := accessReviewPath(in.Org)
	if err != nil {
		return "", err
	}
	if in.Days != 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	var out json.RawMessage
	err = s.get(ctx, path, &out)
	return string(out), err
}

func (s *session) retireUnusedAccess(ctx context.Context, in retireAccessInput) (string, error) {
	path, err := accessReviewPath(in.Org)
	if err != nil {
		return "", err
	}
	var out json.RawMessage
	if err := s.post(ctx, path, map[string]any{"keys": in.Keys, "days": in.Days, "confirm": in.Confirm}, &out); err != nil {
		return "", err
	}
	// Confirmado y sin retirar ninguno es un fallo; el porqué de cada uno va en el texto.
	var got struct {
		Applied bool `json:"applied"`
		Results []struct {
			Done bool `json:"done"`
		} `json:"results"`
	}
	if json.Unmarshal(out, &got) == nil && got.Applied && len(got.Results) > 0 {
		retired := false
		for _, r := range got.Results {
			retired = retired || r.Done
		}
		if !retired {
			return "", errors.New("No se retiró nada: " + string(out))
		}
	}
	return string(out), nil
}

func (s *session) setAccessReviewReminder(ctx context.Context, in accessReminderInput) (string, error) {
	path, err := accessReviewPath(in.Org)
	if err != nil {
		return "", err
	}
	var out json.RawMessage
	err = s.call(ctx, http.MethodPut, path+"/reminder", map[string]any{"remind": in.Remind}, &out)
	return string(out), err
}
