package mcpsrv

// La página de estado del servicio y sus incidentes: /api/v1/instance/status-page. Solo para la persona que administra la
// instalación.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerServiceStatusTools(srv *mcp.Server, s *session) {
	add(srv, "instance_status_page", "Página de estado del servicio", "Si la página de estado está publicada, sus partes e incidentes del servicio (los de proyectos, incidents). Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceStatusPage)
	add(srv, "set_instance_status_page", "Publicar o retirar la página de estado", "Publica (visible sin entrar) o retira la página de estado. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceStatusPage)
	add(srv, "open_service_incident", "Abrir un incidente del servicio", "Abre un incidente público de la instalación y avisa a quien la sigue: sin datos internos. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.openServiceIncident)
	add(srv, "update_service_incident", "Actualizar un incidente del servicio", "Añade texto a un incidente del servicio y con close lo cierra; puede ser público. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.updateServiceIncident)
}

type instanceStatusPageIn struct{}

type setInstanceStatusPageIn struct {
	Public *bool `json:"public" jsonschema:"true la publica, false la retira"`
}

type openServiceIncidentIn struct {
	Title string `json:"title" jsonschema:"título corto"`
	Body  string `json:"body" jsonschema:"qué está pasando"`
	Part  string `json:"part,omitempty" jsonschema:"web, codigo o trabajos; vacío si no es de una parte"`
}

type updateServiceIncidentIn struct {
	ID    string `json:"id" jsonschema:"identificador, como lo da instance_status_page"`
	Body  string `json:"body,omitempty" jsonschema:"qué contar; al cerrar sin texto queda «Resuelto.»"`
	Close bool   `json:"close,omitempty" jsonschema:"true: se cierra"`
}

type serviceIncidentOut struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Opened  string `json:"opened_at"`
	Closed  string `json:"closed_at"`
	Updates []struct {
		Body string `json:"body"`
		At   string `json:"at"`
	} `json:"updates"`
}

type serviceStatusOut struct {
	Public    bool `json:"public"`
	Followers int  `json:"followers"`
	Parts     []struct {
		Name string `json:"name"`
		OK   bool   `json:"ok"`
	} `json:"parts"`
	Open []serviceIncidentOut `json:"open"`
	Past []serviceIncidentOut `json:"past"`
}

func serviceStatusText(ctx context.Context, x serviceStatusOut) string {
	t := newText(ctx, textInput{})
	t.line("Publicada: %v. Siguen por correo: %d.", x.Public, x.Followers)
	for _, p := range x.Parts {
		t.line("%s: responde=%v", p.Name, p.OK)
	}
	if len(x.Open) == 0 {
		t.line("No hay incidentes abiertos.")
	}
	for _, in := range x.Open {
		t.line("ABIERTO %s: %s (desde %s)", in.ID, in.Title, in.Opened)
		for _, u := range in.Updates {
			t.line("  %s: %s", u.At, u.Body)
		}
	}
	for _, in := range x.Past {
		t.line("cerrado %s: %s (%s a %s)", in.ID, in.Title, in.Opened, in.Closed)
	}
	return t.finish()
}

func (s *session) serviceStatusCall(ctx context.Context, method, path string, body any) (string, error) {
	var out serviceStatusOut
	if err := s.call(ctx, method, "/api/v1/instance/status-page"+path, body, &out); err != nil {
		return "", err
	}
	return serviceStatusText(ctx, out), nil
}

func (s *session) instanceStatusPage(ctx context.Context, _ instanceStatusPageIn) (string, error) {
	return s.serviceStatusCall(ctx, http.MethodGet, "", nil)
}

func (s *session) setInstanceStatusPage(ctx context.Context, in setInstanceStatusPageIn) (string, error) {
	if in.Public == nil {
		return "", errors.New("di «public»: true o false")
	}
	return s.serviceStatusCall(ctx, http.MethodPut, "", map[string]bool{"public": *in.Public})
}

func (s *session) openServiceIncident(ctx context.Context, in openServiceIncidentIn) (string, error) {
	return s.serviceStatusCall(ctx, http.MethodPost, "/incidents", map[string]string{"title": in.Title, "body": in.Body, "part": in.Part})
}

func (s *session) updateServiceIncident(ctx context.Context, in updateServiceIncidentIn) (string, error) {
	if in.ID == "" || in.ID == "." || in.ID == ".." || strings.ContainsAny(in.ID, "/?#%") {
		return "", errors.New("«id» es el identificador que da instance_status_page")
	}
	return s.serviceStatusCall(ctx, http.MethodPost, "/incidents/"+url.PathEscape(in.ID), map[string]any{"body": in.Body, "close": in.Close})
}
