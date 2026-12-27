package mcpsrv

// El anuncio de un proyecto (GET, PUT y DELETE …/announcement).

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type projectAnnouncementInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
}

type setProjectAnnouncementInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Text    string `json:"text,omitempty" jsonschema:"el anuncio, en una línea, 300 caracteres como mucho; vacío lo quita"`
	Days    int    `json:"days,omitempty" jsonschema:"cuántos días se enseña, de 1 a 30; 7 si no va"`
}

func registerProjectAnnouncement(srv *mcp.Server, s *session) {
	add(srv, "project_announcement", "El anuncio de un proyecto", "El anuncio que un proyecto enseña arriba de sus páginas, si hay uno.", true, s.projectAnnouncement)
	add(srv, "set_project_announcement", "Publicar el anuncio de un proyecto", "Publica el anuncio de un proyecto, en lugar del que hubiera, a la vista de quien puede leerlo; sin text lo quita. Solo si te lo pidieron. Pide project.settings.", false, s.setProjectAnnouncement)
}

func (s *session) projectAnnouncement(ctx context.Context, in projectAnnouncementInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Text string `json:"text"`
		Ends string `json:"ends_at"`
	}
	if err := s.get(ctx, base+"/announcement", &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if out.Text == "" {
		t.line("No hay ningún anuncio.")
	} else {
		t.line("Hasta %s:", t.inline(out.Ends, 40))
		t.foreign(func() { t.markdown(out.Text, 400) })
	}
	return t.finish(), nil
}

func (s *session) setProjectAnnouncement(ctx context.Context, in setProjectAnnouncementInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Text) == "" {
		if err := s.call(ctx, http.MethodDelete, base+"/announcement", nil, nil); err != nil {
			return "", err
		}
		t := newText(ctx, textInput{})
		t.line("%s", s.dice("Anuncio quitado."))
		return t.finish(), nil
	}
	var out struct {
		Ends string `json:"ends_at"`
	}
	if err := s.call(ctx, http.MethodPut, base+"/announcement", map[string]any{"text": in.Text, "days": in.Days}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Anuncio publicado, hasta %s."), t.inline(out.Ends, 40))
	return t.finish(), nil
}
