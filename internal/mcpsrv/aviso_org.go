package mcpsrv

// El aviso de una organización para sus miembros. Lo decide /api/v1: publicarlo o quitarlo pide org.announce marcado.

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgAnnouncementInput struct {
	Org string `json:"org" jsonschema:"nombre de la organización"`
}

type setOrgAnnouncementInput struct {
	Org  string `json:"org" jsonschema:"nombre de la organización"`
	Text string `json:"text,omitempty" jsonschema:"el aviso, en una línea, 300 caracteres como mucho; vacío lo quita"`
	Days int    `json:"days,omitempty" jsonschema:"cuántos días se enseña, de 1 a 30; 7 si no va"`
}

func registerOrgAnnouncement(srv *mcp.Server, s *session) {
	add(srv, "org_announcement", "El aviso de una organización", "El aviso que una organización enseña a sus miembros, si hay uno. Solo si eres miembro.", true, s.orgAnnouncement)
	add(srv, "set_org_announcement", "Publicar el aviso de una organización", "Publica el aviso que ven los miembros arriba de las páginas de la organización, en lugar del que hubiera; sin text lo quita. Solo si te lo pidieron. Pide org.announce.", false, s.setOrgAnnouncement)
}

func (s *session) orgAnnouncement(ctx context.Context, in orgAnnouncementInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var out struct {
		Text string `json:"text"`
		Ends string `json:"ends_at"`
	}
	if err := s.call(ctx, http.MethodGet, base+"/announcement", nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if out.Text == "" {
		t.line("No hay ningún aviso.")
	} else {
		t.line("Hasta %s:", t.inline(out.Ends, 40))
		t.foreign(func() { t.markdown(out.Text, 400) })
	}
	return t.finish(), nil
}

func (s *session) setOrgAnnouncement(ctx context.Context, in setOrgAnnouncementInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Text) == "" {
		if err := s.call(ctx, http.MethodDelete, base+"/announcement", nil, nil); err != nil {
			return "", err
		}
		t := newText(ctx, textInput{})
		t.line("%s", s.dice("Aviso quitado."))
		return t.finish(), nil
	}
	var out struct {
		Ends string `json:"ends_at"`
	}
	if err := s.call(ctx, http.MethodPut, base+"/announcement", map[string]any{"text": in.Text, "days": in.Days}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Aviso publicado, hasta %s."), t.inline(out.Ends, 40))
	return t.finish(), nil
}
