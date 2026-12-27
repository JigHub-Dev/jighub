package mcpsrv

// «Recordármelo», en MCP.

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reminderInput struct {
	summaryRefInput
	When   string `json:"when,omitempty" jsonschema:"1h, manana, semana, AAAA-MM-DD o RFC 3339; vacío: ver el que haya"`
	Cancel bool   `json:"cancel,omitempty" jsonschema:"true: quitar el recordatorio"`
}

func registerReminders(srv *mcp.Server, s *session) {
	add(srv, "remind_me", "Recordármelo", "Pone, mira o quita un recordatorio de un issue, propuesta o discusión para la persona (o la responsable del agente): aparece en «Avisos» a esa hora.", false, s.remindMe)
}

func (s *session) remindMe(ctx context.Context, in reminderInput) (string, error) {
	path, err := summaryPath(in.summaryRefInput)
	if err != nil {
		return "", err
	}
	path = strings.TrimSuffix(path, "/summary") + "/reminder"
	if in.Cancel {
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return s.dice("Recordatorio quitado."), nil
	}
	var d struct {
		At string `json:"at"`
	}
	if in.When == "" {
		if err := s.get(ctx, path, &d); err != nil {
			return "", err
		}
		if d.At == "" {
			return s.dice("No hay ningún recordatorio puesto."), nil
		}
		return s.dice("Se recordará el ") + d.At + ".", nil
	}
	if err := s.call(ctx, http.MethodPut, path, map[string]any{"when": in.When}, &d); err != nil {
		return "", err
	}
	return s.dice("Puesto para el ") + d.At + "." + s.deshacer(s.dice("remind_me con cancel=true lo quita")), nil
}
