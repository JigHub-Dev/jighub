package mcpsrv

// Las búsquedas guardadas de issues de la cuenta (/api/v1/user/issue-views), como `jh issue vistas`. Las de código son
// saved_searches; los filtros de un proyecto, issue_filters.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type saveIssueViewInput struct {
	ID    string `json:"id,omitempty" jsonschema:"para cambiar una guardada; sin él se guarda una nueva"`
	Name  string `json:"name,omitempty" jsonschema:"nombre, de 1 a 60 caracteres"`
	Query string `json:"query,omitempty" jsonschema:"la búsqueda, con la sintaxis de search_issues (o de la herramienta de su kind); yo es quien la use"`
	Kind  string `json:"kind,omitempty" jsonschema:"al guardar una nueva: issues (por defecto), discusiones (search_discussions) o proyectos (explore_projects)"`
}

type listIssueViewsInput struct {
	Kind string `json:"kind,omitempty" jsonschema:"issues (por defecto), discusiones o proyectos"`
	textInput
}

type issueViewRef struct {
	ID string `json:"id" jsonschema:"el identificador que da list_issue_views"`
}

type issueViewOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Query string `json:"query"`
}

func registerIssueViews(srv *mcp.Server, s *session) {
	add(srv, "list_issue_views", "Tus búsquedas guardadas", "Las búsquedas que guardó tu cuenta, con su consulta: de issues o, con kind, de discusiones o de proyectos. Para usar una, search_issues, search_discussions o explore_projects. Pide user.community.", true, s.listIssueViews)
	add(srv, "save_issue_view", "Guardar una búsqueda", "Guarda en tu cuenta una búsqueda de issues o, con kind, de discusiones o de proyectos (hasta 20 de cada) o, con id, cambia su nombre o su consulta.", false, s.saveIssueView)
	add(srv, "delete_issue_view", "Quitar una búsqueda de issues", "Borra una búsqueda de issues guardada en tu cuenta.", false, s.deleteIssueView)
}

func (s *session) listIssueViews(ctx context.Context, in listIssueViewsInput) (string, error) {
	var d struct {
		Views []issueViewOut `json:"views"`
	}
	path := "/api/v1/user/issue-views"
	if in.Kind != "" {
		path += "?kind=" + url.QueryEscape(in.Kind)
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Views) == 0 {
		t.line("No hay búsquedas guardadas.")
		return t.finish(), nil
	}
	t.open()
	for _, v := range d.Views {
		t.line("- %s [id %s]: %s", t.inline(v.Name, 80), t.inline(v.ID, 40), t.inline(v.Query, 500))
	}
	t.close()
	return t.finish(), nil
}

func issueViewPath(id string) (string, error) {
	u, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return "", errors.New("«id» es el identificador que da list_issue_views")
	}
	return "/api/v1/user/issue-views/" + u.String(), nil
}

func (s *session) saveIssueView(ctx context.Context, in saveIssueViewInput) (string, error) {
	body := map[string]any{}
	if in.Name != "" {
		body["name"] = in.Name
	}
	if in.Query != "" {
		body["query"] = in.Query
	}
	if in.Kind != "" && in.ID == "" {
		body["kind"] = in.Kind
	}
	method, path := http.MethodPost, "/api/v1/user/issue-views"
	if in.ID != "" {
		p, err := issueViewPath(in.ID)
		if err != nil {
			return "", err
		}
		method, path = http.MethodPatch, p
	}
	var out issueViewOut
	if err := s.call(ctx, method, path, body, &out); err != nil {
		return "", err
	}
	said := "Guardada (id " + out.ID + ")."
	if in.ID == "" {
		said += s.deshacer("delete_issue_view con id=" + oneLine(out.ID, 40) + " la quita")
	}
	return said, nil
}

func (s *session) deleteIssueView(ctx context.Context, in issueViewRef) (string, error) {
	path, err := issueViewPath(in.ID)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return s.dice("Búsqueda quitada."), nil
}
