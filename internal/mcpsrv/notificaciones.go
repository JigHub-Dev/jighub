package mcpsrv

// Marcar y guardar avisos propios en MCP: el número es el que my_work escribe entre corchetes.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type markNotificationInput struct {
	ID    string `json:"id" jsonschema:"id del aviso o de la mención, el que sale entre corchetes en my_work"`
	State string `json:"state,omitempty" jsonschema:"hecha (por defecto) o vista; no se manda junto con saved"`
	Saved *bool  `json:"saved,omitempty" jsonschema:"true guarda el aviso para volver a él, false lo quita de guardados; sin state"`
}

func registerNotificationMark(srv *mcp.Server, s *session) {
	add(srv, "mark_notification", "Marcar un aviso", "Marca como hecho (o visto) un aviso tuyo de my_work, para no volver a atenderlo; con saved lo guarda o lo quita de guardados. El token necesita user.notifications.", false, s.markNotification)
}

func (s *session) markNotification(ctx context.Context, in markNotificationInput) (string, error) {
	// Va dentro de la ruta: solo un número o un uuid.
	if in.ID == "" || strings.Trim(in.ID, "0123456789abcdefABCDEF-") != "" {
		return "", errors.New("id es el número o el uuid que sale entre corchetes en my_work")
	}
	body := map[string]any{}
	if in.Saved != nil {
		body["saved"] = *in.Saved
	} else if in.State == "" {
		in.State = "hecha"
	}
	if in.State != "" {
		body["state"] = in.State // con saved a la vez, la API lo rechaza
	}
	var out struct {
		State string `json:"state"`
		Saved bool   `json:"saved"`
	}
	id := in.ID
	if err := s.call(ctx, http.MethodPut, "/api/v1/user/notifications/"+id, body, &out); err != nil {
		return "", err
	}
	switch {
	case in.Saved == nil:
		return "Aviso " + id + ": " + out.State + ".", nil
	case out.Saved:
		return "Aviso " + id + ": guardado.", nil
	case *in.Saved:
		return "Aviso " + id + ": no se guardó; los hechos y los resúmenes no se guardan.", nil
	}
	return "Aviso " + id + ": quitado de guardados.", nil
}
