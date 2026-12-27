package mcpsrv

// Cambiar el nombre, la descripción o las secciones de un proyecto desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type editProjectInput struct {
	Project     string  `json:"project" jsonschema:"org/proyecto"`
	Title       *string `json:"title,omitempty" jsonschema:"el nombre que se enseña; la dirección no cambia"`
	Description *string `json:"description,omitempty"`
	Issues      *bool   `json:"issues,omitempty" jsonschema:"encender o apagar los issues"`
	Wiki        *bool   `json:"wiki,omitempty" jsonschema:"encender o apagar la wiki"`
	Discussions *bool   `json:"discussions,omitempty" jsonschema:"encender o apagar las discusiones"`
	// Solo lectura: se ve, no se escribe.
	WikiReadOnly        *bool `json:"wiki_read_only,omitempty" jsonschema:"dejar la wiki en solo lectura, o devolverle la escritura"`
	DiscussionsReadOnly *bool `json:"discussions_read_only,omitempty" jsonschema:"dejar las discusiones en solo lectura, o devolverles la escritura"`
}

func registerProjectEdit(srv *mcp.Server, s *session) {
	add(srv, "edit_project", "Editar un proyecto", "Cambia nombre visible, descripción o secciones: encendidas, apagadas o en solo lectura (apagar no borra). Úsala solo si te lo pidieron. Pide project.settings; las secciones, project.sections, y un agente no enciende una con contenido.", false, s.editProject)
}

func (s *session) editProject(ctx context.Context, in editProjectInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	change := map[string]any{}
	if in.Title != nil {
		change["name"] = *in.Title
	}
	if in.Description != nil {
		change["description"] = *in.Description
	}
	sections := map[string]any{}
	for name, v := range map[string]*bool{"issues": in.Issues, "wiki": in.Wiki, "discussions": in.Discussions,
		"wiki_read_only": in.WikiReadOnly, "discussions_read_only": in.DiscussionsReadOnly} {
		if v != nil {
			sections[name] = *v
		}
	}
	if len(sections) > 0 {
		change["sections"] = sections
	}
	if len(change) == 0 {
		return "", errors.New("no hay nada que cambiar: pon title, description o una sección")
	}
	if err := s.call(ctx, http.MethodPatch, base, change, nil); err != nil {
		return "", err
	}
	t := &text{}
	t.line("%s", s.dice("Proyecto cambiado."))
	return t.finish(), nil
}
