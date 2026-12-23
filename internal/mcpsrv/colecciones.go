package mcpsrv

// Curar colecciones: crear, cambiar y borrar. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type collectionInput struct {
	Action         string   `json:"action" jsonschema:"create, edit o delete"`
	Org            string   `json:"org,omitempty" jsonschema:"para create: la organización dueña"`
	Slug           string   `json:"slug,omitempty" jsonschema:"dirección de la colección; en create sale del título si falta"`
	Title          string   `json:"title,omitempty" jsonschema:"título"`
	Description    string   `json:"description,omitempty" jsonschema:"descripción"`
	Projects       []string `json:"projects,omitempty" jsonschema:"org/proyecto, en orden; en edit reemplaza la lista"`
	AddProjects    []string `json:"add_projects,omitempty" jsonschema:"en edit: proyectos que se ponen"`
	RemoveProjects []string `json:"remove_projects,omitempty" jsonschema:"en edit: proyectos que se quitan"`
	idemInput
}

func registerCollections(srv *mcp.Server, s *session) {
	addCreate(srv, "manage_collection", "Crear, cambiar o borrar una colección", "Colecciones de una organización; borrar no borra proyectos; solo si te lo pidieron. Pide org.collections y ser dueño.", s.manageCollection)
}

func (s *session) manageCollection(ctx context.Context, in collectionInput) (string, error) {
	slug := strings.TrimSpace(in.Slug)
	if in.Action != "create" && (slug == "" || slug == "." || slug == ".." || strings.ContainsAny(slug, "/?#%")) {
		return "", errors.New("«slug» es la dirección de la colección")
	}
	body := map[string]any{}
	if in.Title != "" {
		body["title"] = in.Title
	}
	if in.Description != "" {
		body["description"] = in.Description
	}
	if len(in.Projects) > 0 {
		body["projects"] = in.Projects
	}
	var got struct {
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}
	path := "/api/v1/collections/" + url.PathEscape(slug)
	switch in.Action {
	case "create":
		body["org"] = in.Org
		if slug != "" {
			body["slug"] = slug
		}
		if err := s.post(ctx, "/api/v1/collections", body, &got); err != nil {
			return "", err
		}
		return "Colección creada: " + got.URL + "\nSe cambia con action=edit; borrarla lo hace una persona.", nil
	case "edit":
		if len(in.AddProjects) > 0 {
			body["add_projects"] = in.AddProjects
		}
		if len(in.RemoveProjects) > 0 {
			body["remove_projects"] = in.RemoveProjects
		}
		if len(body) == 0 {
			return "", errors.New("di qué cambias")
		}
		if err := s.call(ctx, http.MethodPatch, path, body, &got); err != nil {
			return "", err
		}
		return "Colección guardada: " + got.URL, nil
	case "delete":
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return "Colección borrada.", nil
	}
	return "", errors.New("«action» es create, edit o delete")
}
