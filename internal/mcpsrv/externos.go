package mcpsrv

// Quitar colaboradores externos. Lo decide /api/v1: org.outside.remove marcado y ser dueño.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type outsideRemoveInput struct {
	Org     string `json:"org" jsonschema:"organización (nombre corto)"`
	Account string `json:"account" jsonschema:"nombre de la cuenta externa"`
	Project string `json:"project,omitempty" jsonschema:"solo ese proyecto; sin él, todo lo de la organización"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"sin él solo dice qué se quitaría"`
}

func registerOutsideRemove(srv *mcp.Server, s *session) {
	add(srv, "remove_outside_collaborator", "Quitar un colaborador externo", "Quita accesos a una cuenta externa. Sin confirm solo dice a qué llega: enséñalo a tu responsable. Solo si te lo pidieron. Pide org.outside.remove.", false, s.removeOutsideCollaborator)
}

func (s *session) removeOutsideCollaborator(ctx context.Context, in outsideRemoveInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	account := strings.TrimPrefix(in.Account, "@")
	if account == "" || account == "." || account == ".." || strings.ContainsAny(account, "/?#%") {
		return "", errors.New("«account» es el nombre de la cuenta")
	}
	q := url.Values{}
	if in.Project != "" {
		q.Set("project", in.Project)
	}
	if in.Confirm {
		q.Set("confirm", "true")
	}
	path := base + "/outside-collaborators/" + url.PathEscape(account)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out json.RawMessage
	err = s.call(ctx, http.MethodDelete, path, nil, &out)
	return string(out), err
}
