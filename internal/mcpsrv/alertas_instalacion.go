package mcpsrv

// Qué comprobaciones de la instalación avisan y a quién: /api/v1/instance/alerts. Solo para la persona que la administra.

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceAlerts(srv *mcp.Server, s *session) {
	add(srv, "instance_alerts", "Avisos de la instalación", "Comprobaciones de salud que avisan, a quién y cuáles están silenciadas. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceAlerts)
	add(srv, "set_instance_alert", "Cambiar un aviso de la instalación", "Por dónde y a quién avisa una comprobación de salud, o la silencia (puede dejar sin avisos): solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceAlert)
}

type instanceAlertsIn struct{}

type setInstanceAlertIn struct {
	Check      string    `json:"check" jsonschema:"clave de la comprobación, como sale en instance_alerts"`
	Email      *bool     `json:"email,omitempty" jsonschema:"avisar por correo"`
	Webhook    *bool     `json:"webhook,omitempty" jsonschema:"avisar por webhook"`
	Recipients *[]string `json:"recipients,omitempty" jsonschema:"usuarios que administran y reciben el correo; lista vacía: todos"`
	MuteHours  *int      `json:"mute_hours,omitempty" jsonschema:"callarla estas horas desde ahora (hasta 2160); 0 quita el silencio"`
	Reset      bool      `json:"reset,omitempty" jsonschema:"volver a lo de fábrica; sin nada más"`
}

type instanceAlertsOut struct {
	Alerts []struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		Email      bool     `json:"email"`
		Webhook    bool     `json:"webhook"`
		Recipients []string `json:"recipients"`
		Muted      string   `json:"muted_until"`
	} `json:"alerts"`
}

func (s *session) instanceAlerts(ctx context.Context, _ instanceAlertsIn) (string, error) {
	var out instanceAlertsOut
	if err := s.get(ctx, "/api/v1/instance/alerts", &out); err != nil {
		return "", err
	}
	return alertsText(ctx, out), nil
}

func (s *session) setInstanceAlert(ctx context.Context, in setInstanceAlertIn) (string, error) {
	var out instanceAlertsOut
	path := "/api/v1/instance/alerts/" + url.PathEscape(in.Check)
	var err error
	if in.Reset {
		err = s.call(ctx, http.MethodDelete, path, nil, &out)
	} else {
		body := map[string]any{}
		if in.Email != nil {
			body["email"] = *in.Email
		}
		if in.Webhook != nil {
			body["webhook"] = *in.Webhook
		}
		if in.Recipients != nil {
			body["recipients"] = *in.Recipients
		}
		if in.MuteHours != nil {
			body["mute_hours"] = *in.MuteHours
		}
		err = s.call(ctx, http.MethodPut, path, body, &out)
	}
	if err != nil {
		return "", err
	}
	return alertsText(ctx, out), nil
}

func alertsText(ctx context.Context, x instanceAlertsOut) string {
	t := newText(ctx, textInput{})
	t.line("Avisos de cada comprobación:")
	for _, a := range x.Alerts {
		to := "todos los que administran"
		if len(a.Recipients) > 0 {
			to = strings.Join(a.Recipients, ", ")
		}
		muted := ""
		if a.Muted != "" {
			muted = "; silenciada hasta " + a.Muted
		}
		t.line("%s (%s): correo %t (a %s), webhook %t%s", a.Key, a.Name, a.Email, to, a.Webhook, muted)
	}
	return t.finish()
}
