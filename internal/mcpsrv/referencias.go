package mcpsrv

// Referencias automáticas («JIRA-123» como enlace), de un proyecto o de una organización: lo que dice la API (…/autolinks),
// que es quien valida y da permiso.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerAutolinks(srv *mcp.Server, s *session) {
	add(srv, "list_autolinks", "Referencias automáticas", "Las reglas que convierten «JIRA-123» en enlace: las de un proyecto (project; pide project.settings) o las de una organización (org). Da uno de los dos.", true, s.listAutolinks)
	addCreate(srv, "set_autolink", "Crear o cambiar una referencia automática", "Regla de referencias automáticas del proyecto (project.settings) o la organización (org.defaults), con <num> en url_template. Solo si te lo pidieron: vale para todo lo ya escrito.", s.setAutolink)
	add(srv, "delete_autolink", "Quitar una referencia automática", "Quita una regla del proyecto (project; pide project.settings) o de la organización (org; pide org.defaults) por su id (list_autolinks). Solo si te lo pidieron.", false, s.deleteAutolink)
}

type listAutolinksIn struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"organización, para sus reglas"`
	Cursor  string `json:"cursor,omitempty"`
}

type autolinkRule struct {
	ID          string `json:"id"`
	Prefix      string `json:"prefix"`
	URLTemplate string `json:"url_template"`
}

func (s *session) listAutolinks(ctx context.Context, in listAutolinksIn) (string, error) {
	path, err := autolinkPath(in.Project, in.Org, "")
	if err != nil {
		return "", err
	}
	if in.Cursor != "" {
		path += "?cursor=" + url.QueryEscape(in.Cursor)
	}
	var out struct {
		Data       []autolinkRule `json:"data"`
		NextCursor *string        `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	for _, x := range out.Data {
		t.line("%s  %s  %s", x.ID, x.Prefix, x.URLTemplate)
	}
	if len(out.Data) == 0 {
		t.line("No hay referencias automáticas.")
	}
	if out.NextCursor != nil && *out.NextCursor != "" {
		t.line("Hay más: cursor=%s", *out.NextCursor)
	}
	return t.finish(), nil
}

type setAutolinkIn struct {
	Project     string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org         string `json:"org,omitempty" jsonschema:"organización, para sus reglas; en lugar de project"`
	ID          string `json:"id,omitempty" jsonschema:"la regla que se cambia; sin él se crea"`
	Prefix      string `json:"prefix"`
	URLTemplate string `json:"url_template" jsonschema:"dirección http(s) con <num> donde va el número"`
	idemInput
}

// autolinkPath es la ruta de las reglas del proyecto o de la organización (uno de los dos), o la de una si id no está vacío.
func autolinkPath(project, org, id string) (string, error) {
	var path string
	org = strings.TrimSpace(org)
	switch {
	case (org == "") == (strings.TrimSpace(project) == ""):
		return "", errors.New("da «project» o «org», uno de los dos")
	case org != "":
		if org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
			return "", errors.New("«org» es el nombre de la organización")
		}
		path = "/api/v1/orgs/" + url.PathEscape(org)
	default:
		var err error
		if path, err = projectPath(project); err != nil {
			return "", err
		}
	}
	path += "/autolinks"
	if id != "" {
		u, err := uuid.Parse(id)
		if err != nil {
			return "", errors.New("«id» es el que da list_autolinks")
		}
		path += "/" + u.String()
	}
	return path, nil
}

func (s *session) setAutolink(ctx context.Context, in setAutolinkIn) (string, error) {
	path, err := autolinkPath(in.Project, in.Org, in.ID)
	if err != nil {
		return "", err
	}
	method := http.MethodPost
	if in.ID != "" {
		method = http.MethodPatch
	}
	var out autolinkRule
	if err := s.call(ctx, method, path, map[string]any{"prefix": in.Prefix, "url_template": in.URLTemplate}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%s  %s  %s", out.ID, out.Prefix, out.URLTemplate)
	if method == http.MethodPost {
		t.line("Para deshacerlo: delete_autolink con id=%s.", t.inline(out.ID, 40))
	}
	return t.finish(), nil
}

type deleteAutolinkIn struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"organización, para sus reglas; en lugar de project"`
	ID      string `json:"id"`
}

func (s *session) deleteAutolink(ctx context.Context, in deleteAutolinkIn) (string, error) {
	if in.ID == "" {
		return "", errors.New("falta «id»")
	}
	path, err := autolinkPath(in.Project, in.Org, in.ID)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return "Referencia quitada.", nil
}
