package mcpsrv

// Marcar avisos propios en MCP: el número es el que my_work escribe entre corchetes.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type markNotificationInput struct {
	ID    int64  `json:"id" jsonschema:"número del aviso, el que sale entre corchetes en my_work"`
	State string `json:"state,omitempty" jsonschema:"hecha (por defecto) o vista"`
}

func registerNotificationMark(srv *mcp.Server, s *session) {
	add(srv, "mark_notification", "Marcar un aviso", "Marca como hecho (o visto) un aviso tuyo de my_work, para no volver a atenderlo. El token necesita user.notifications.", false, s.markNotification)
}

func (s *session) markNotification(ctx context.Context, in markNotificationInput) (string, error) {
	if in.State == "" {
		in.State = "hecha"
	}
	var out struct {
		State string `json:"state"`
	}
	id := strconv.FormatInt(in.ID, 10)
	if err := s.call(ctx, http.MethodPut, "/api/v1/user/notifications/"+id, map[string]any{"state": in.State}, &out); err != nil {
		return "", err
	}
	return "Aviso " + id + ": " + out.State + ".", nil
}
