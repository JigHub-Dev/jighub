package mcpsrv

// Con qué nacen los proyectos de una organización y de cuál salen sus discusiones. Lo decide /api/v1: org.defaults marcado y,
// si es un agente, su responsable dueño. Las referencias de la organización van en referencias.go.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgNewProjectsInput struct {
	Org         string           `json:"org" jsonschema:"nombre de la organización"`
	Visibility  *string          `json:"visibility,omitempty" jsonschema:"private, internal o public; con un token no puede ser más abierta que la actual"`
	Labels      *[]orgLabelInput `json:"labels,omitempty" jsonschema:"el juego entero de etiquetas de los proyectos nuevos; [] son las de fábrica"`
	SectionsOff *[]string        `json:"sections_off,omitempty" jsonschema:"secciones que nacen apagadas: issues, wiki, discussions"`
}

type orgLabelInput struct {
	Name        string `json:"name"`
	Color       string `json:"color" jsonschema:"hexadecimal sin #"`
	Description string `json:"description,omitempty"`
}

type orgDiscussionsInput struct {
	Org     string `json:"org" jsonschema:"nombre de la organización"`
	Project string `json:"project,omitempty" jsonschema:"nombre corto del proyecto del que salen; vacío las quita"`
}

func registerOrgDefaults(srv *mcp.Server, s *session) {
	add(srv, "set_org_discussions_project", "Elegir de dónde salen las discusiones de la organización", "Elige el proyecto del que salen las discusiones de una organización (sus categorías son las de ese proyecto) o, sin project, las quita. Solo si te lo pidieron. Pide org.defaults.", false, s.setOrgDiscussions)
	add(srv, "set_org_new_projects", "Cambiar con qué nacen los proyectos nuevos", "Cambia la visibilidad que se propone, las etiquetas y las secciones apagadas de los proyectos nuevos de una organización; solo lo que mandes. Solo si te lo pidieron. Pide org.defaults.", false, s.setOrgNewProjects)
}

func orgPath(org string) (string, error) {
	org = strings.TrimSpace(org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre de la organización")
	}
	return "/api/v1/orgs/" + url.PathEscape(org), nil
}

// isOrgName dice si name vale como nombre corto de organización, con la misma regla que orgPath.
func isOrgName(name string) bool {
	_, err := orgPath(name)
	return err == nil
}

func (s *session) orgPut(ctx context.Context, path string, body any) (string, error) {
	var out json.RawMessage
	if err := s.call(ctx, http.MethodPut, path, body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%s", t.path(strings.TrimSpace(string(out))))
	return t.finish(), nil
}

func (s *session) setOrgNewProjects(ctx context.Context, in orgNewProjectsInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if in.Visibility != nil {
		body["visibility"] = *in.Visibility
	}
	if in.Labels != nil {
		body["labels"] = *in.Labels
	}
	if in.SectionsOff != nil {
		body["sections_off"] = *in.SectionsOff
	}
	return s.orgPut(ctx, base+"/new-projects", body)
}

func (s *session) setOrgDiscussions(ctx context.Context, in orgDiscussionsInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	return s.orgPut(ctx, base+"/discussions-project", map[string]any{"project": in.Project})
}
