package mcpsrv

// Salir de una organización. Lo decide /api/v1: org.leave marcado, una persona y que no sea dueña.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgLeaveInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
}

func registerOrgLeave(srv *mcp.Server, s *session) {
	add(srv, "leave_org", "Salir de una organización", "Saca tu cuenta (de persona) de una organización en la que no eres dueña; para volver hace falta otra invitación. Solo si te lo pidieron. Pide org.leave.", false, s.leaveOrg)
}

func (s *session) leaveOrg(ctx context.Context, in orgLeaveInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, base+"/membership", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Saliste de ") + in.Org + ".", nil
}
