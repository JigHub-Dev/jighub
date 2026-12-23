package mcpsrv

// Cómo va la instalación: GET /api/v1/instance/health. Solo para la persona que la administra.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceHealth(srv *mcp.Server, s *session) {
	add(srv, "instance_health", "Cómo va la instalación", "Base de datos, jigd, cola, respaldos, disco, memoria, certificado y correo, y qué hacer con lo que esté mal. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceHealth)
}

type instanceHealthIn struct{ textInput }

func (s *session) instanceHealth(ctx context.Context, in instanceHealthIn) (string, error) {
	var out struct {
		OK       bool     `json:"ok"`
		Channels []string `json:"channels"`
		Checks   []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Detail string `json:"detail"`
			Remedy string `json:"remedy"`
			Muted  string `json:"muted_until"`
		} `json:"checks"`
	}
	if err := s.get(ctx, "/api/v1/instance/health", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if out.OK {
		t.line("No hay nada mal en la instalación.")
	} else {
		t.line("Hay cosas mal en la instalación.")
	}
	for _, c := range out.Checks {
		muted := ""
		if c.Muted != "" {
			muted = " (silenciada hasta " + c.Muted + ")"
		}
		t.line("- %s: %s. %s %s%s", c.Name, enClaro(c.State), c.Detail, c.Remedy, muted)
	}
	if len(out.Channels) == 0 {
		t.line("Nadie recibe los avisos: falta el correo saliente o JIGHUB_ALERT_WEBHOOK_URL.")
	}
	return t.finish(), nil
}
