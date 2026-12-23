package mcpsrv

// Ajustes de avisos de la cuenta del token. Todo lo decide /api/v1.

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noNotifySettingsInput struct{}

type notifySettingsInput struct {
	Immediate    *bool           `json:"immediate,omitempty" jsonschema:"correo enseguida para avisos de operación"`
	Digest       *string         `json:"digest,omitempty" jsonschema:"nunca, hora o dia"`
	Emails       map[string]bool `json:"emails,omitempty" jsonschema:"tipo de aviso: si llega por correo; las claves las da notification_settings"`
	MuteAgents   []string        `json:"mute_agents,omitempty" jsonschema:"agentes que dejan de generar avisos"`
	UnmuteAgents []string        `json:"unmute_agents,omitempty" jsonschema:"agentes que vuelven a generarlos"`
	QueueNew     *bool           `json:"queue_new,omitempty" jsonschema:"avisar de trabajo nuevo en las colas de sus agentes"`
	Affects      *bool           `json:"affects_outside,omitempty" jsonschema:"avisar de propuestas de otros proyectos que cambian algo que usa uno que mantiene"`
}

func registerNotifySettings(srv *mcp.Server, s *session) {
	add(srv, "notification_settings", "Ajustes de avisos", "Qué avisos llegan por correo a la cuenta y qué agentes tiene silenciados. No incluye la dirección de correo.", true, s.notificationSettings)
	add(srv, "set_notification_settings", "Cambiar los ajustes de avisos", "Cambia qué llega por correo y qué agentes se silencian; lo que no mandas se queda. Hazlo solo si te lo pidieron. Necesita el permiso user.notification_settings; un agente no puede.", false, s.setNotificationSettings)
}

func (s *session) notificationSettings(ctx context.Context, _ noNotifySettingsInput) (string, error) {
	var out json.RawMessage
	if err := s.get(ctx, "/api/v1/user/notification-settings", &out); err != nil {
		return "", err
	}
	return string(out), nil
}

func (s *session) setNotificationSettings(ctx context.Context, in notifySettingsInput) (string, error) {
	var out json.RawMessage
	if err := s.call(ctx, http.MethodPatch, "/api/v1/user/notification-settings", in, &out); err != nil {
		return "", err
	}
	return string(out), nil
}
