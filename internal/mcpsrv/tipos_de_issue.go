package mcpsrv

// Los tipos de issue de una organización desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type issueTypesInput struct {
	Org string `json:"org" jsonschema:"la organización"`
	textInput
}

type saveIssueTypeInput struct {
	Org   string `json:"org" jsonschema:"la organización"`
	Type  string `json:"type,omitempty" jsonschema:"el nombre del tipo que se cambia; vacío para crear uno"`
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty" jsonschema:"seis cifras hexadecimales"`
}

type deleteIssueTypeInput struct {
	Org     string `json:"org" jsonschema:"la organización"`
	Type    string `json:"type" jsonschema:"el nombre del tipo"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"sin true solo dice cuántos issues lo tienen"`
}

type issueTypeOut struct {
	Name   string `json:"name"`
	Color  string `json:"color"`
	Issues int    `json:"issues"`
	URL    string `json:"url"` // solo al crearlo
}

func registerIssueTypes(srv *mcp.Server, s *session) {
	const who = " Pide org.issue_types y ser dueño."
	add(srv, "list_issue_types", "Tipos de issue de la organización", "Los tipos de issue que la organización define, con color y cuántos issues tienen."+who, true, s.listIssueTypes)
	add(srv, "save_issue_type", "Crear o cambiar un tipo de issue", "Crea un tipo (name y color) o cambia el que digas en type. Solo si te lo pidieron."+who, false, s.saveIssueType)
	add(srv, "delete_issue_type", "Borrar un tipo de issue", "Borra un tipo: sus issues quedan sin él. Sin confirm solo dice cuántos son. Solo si te lo pidieron."+who, false, s.deleteIssueType)
}

// issueTypesBase es la ruta de los tipos de una organización y, con kind, la de uno.
func issueTypesBase(org, kind string) (string, error) {
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	path := "/api/v1/orgs/" + url.PathEscape(org) + "/issue-types"
	if kind == "" {
		return path, nil
	}
	if kind == "." || kind == ".." || strings.ContainsAny(kind, "/?#%") {
		return "", errors.New("«type» es el nombre del tipo")
	}
	return path + "/" + url.PathEscape(kind), nil
}

func (s *session) listIssueTypes(ctx context.Context, in issueTypesInput) (string, error) {
	path, err := issueTypesBase(in.Org, "")
	if err != nil {
		return "", err
	}
	var types []issueTypeOut
	if err := s.get(ctx, path, &types); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(types) == 0 {
		t.line("No hay tipos de issue.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range types {
		t.line("%s  #%s  %d issues", t.inline(x.Name, 60), t.inline(x.Color, 10), x.Issues)
	}
	t.close()
	return t.finish(), nil
}

func (s *session) saveIssueType(ctx context.Context, in saveIssueTypeInput) (string, error) {
	path, err := issueTypesBase(in.Org, in.Type)
	if err != nil {
		return "", err
	}
	body := map[string]any{}
	if in.Name != "" {
		body["name"] = in.Name
	}
	if in.Color != "" {
		body["color"] = in.Color
	}
	method, done := http.MethodPost, "Tipo creado."
	if in.Type != "" {
		method, done = http.MethodPatch, "Tipo cambiado."
	}
	if len(body) == 0 {
		return "", errors.New("pon «name» o «color»")
	}
	var made issueTypeOut
	if err := s.call(ctx, method, path, body, &made); err != nil {
		return "", err
	}
	t := &text{}
	t.line("%s", done)
	if made.URL != "" {
		t.line("%s", t.inline(made.URL, 300))
	}
	return t.finish(), nil
}

func (s *session) deleteIssueType(ctx context.Context, in deleteIssueTypeInput) (string, error) {
	if in.Type == "" {
		return "", errors.New("«type» es el nombre del tipo")
	}
	path, err := issueTypesBase(in.Org, in.Type)
	if err != nil {
		return "", err
	}
	if in.Confirm {
		path += "?confirm=true"
	}
	var v struct {
		Removed bool `json:"removed"`
		Issues  int  `json:"issues"`
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, &v); err != nil {
		return "", err
	}
	t := &text{}
	if v.Removed {
		t.line("Borrado: %d issues quedaron sin tipo.", v.Issues)
	} else {
		t.line("Lo tienen %d issues. No se ha borrado nada: repite con confirm.", v.Issues)
	}
	return t.finish(), nil
}
