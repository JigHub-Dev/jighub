package mcpsrv

// El aviso de la instalación, arriba de todas las páginas. Lo decide /api/v1: cambiarlo es de quien la administra.

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instanceAnnouncementRoute = "/api/v1/instance/announcement"

type instanceAnnouncementInput struct{}

type setInstanceAnnouncementInput struct {
	Text  string `json:"text,omitempty" jsonschema:"el aviso, en una línea, 300 caracteres como mucho; vacío lo quita"`
	Hours int    `json:"hours,omitempty" jsonschema:"cuántas horas se enseña desde ahora; 24 si no va"`
}

func registerInstanceAnnouncement(srv *mcp.Server, s *session) {
	add(srv, "instance_announcement", "El aviso de la instalación", "El aviso que sale arriba de todas las páginas de esta instalación, si hay uno.", true, s.instanceAnnouncement)
	add(srv, "set_instance_announcement", "Publicar el aviso de la instalación", "Publica el aviso global (sin text lo quita). Solo si te lo pidieron. Pide ser administrador e instance.manage.", false, s.setInstanceAnnouncement)
}

func (s *session) instanceAnnouncement(ctx context.Context, _ instanceAnnouncementInput) (string, error) {
	var out struct {
		Text   string `json:"text"`
		Starts string `json:"starts_at"`
		Ends   string `json:"ends_at"`
		Active bool   `json:"active"`
	}
	if err := s.get(ctx, instanceAnnouncementRoute, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	switch {
	case out.Text == "":
		t.line("No hay ningún aviso.")
		return t.finish(), nil
	case out.Active:
		t.line("A la vista hasta %s:", t.inline(out.Ends, 40))
	default:
		t.line("No está a la vista (de %s a %s):", t.inline(out.Starts, 40), t.inline(out.Ends, 40))
	}
	t.foreign(func() { t.markdown(out.Text, 400) })
	return t.finish(), nil
}

func (s *session) setInstanceAnnouncement(ctx context.Context, in setInstanceAnnouncementInput) (string, error) {
	t := newText(ctx, textInput{})
	if strings.TrimSpace(in.Text) == "" {
		if err := s.call(ctx, http.MethodDelete, instanceAnnouncementRoute, nil, nil); err != nil {
			return "", err
		}
		t.line("%s", s.dice("Aviso quitado."))
		return t.finish(), nil
	}
	body := map[string]any{"text": in.Text}
	if in.Hours != 0 {
		body["hours"] = in.Hours
	}
	var out struct {
		Ends string `json:"ends_at"`
	}
	if err := s.call(ctx, http.MethodPut, instanceAnnouncementRoute, body, &out); err != nil {
		return "", err
	}
	t.line(s.dice("Aviso publicado, hasta %s."), t.inline(out.Ends, 40))
	return t.finish(), nil
}
