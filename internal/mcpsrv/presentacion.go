package mcpsrv

// La presentación pública de un proyecto, desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type presentationInput struct {
	Project     string    `json:"project" jsonschema:"org/proyecto"`
	Description *string   `json:"description,omitempty"`
	Topics      *[]string `json:"topics,omitempty" jsonschema:"sustituyen a los que había; hasta 12"`
	Homepage    *string   `json:"homepage,omitempty"`
	Listed      *bool     `json:"listed,omitempty" jsonschema:"si sale en la galería del inicio; solo un proyecto público"`
	ETag        string    `json:"etag,omitempty" jsonschema:"al cambiar: el etag que dio al leer; si la presentación ya es otra, no se escribe"`
	textInput
}

func registerPresentationTool(srv *mcp.Server, s *session) {
	add(srv, "project_presentation", "Presentación de un proyecto", "Descripción, temas, web y galería del proyecto; sin campos solo lee. Cámbialos solo si te lo pidieron: pide project.settings (listed, además project.visibility).", false, s.projectPresentation)
}

func (s *session) projectPresentation(ctx context.Context, in presentationInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	change := map[string]any{}
	if in.Description != nil {
		change["description"] = *in.Description
	}
	if in.Topics != nil {
		change["topics"] = *in.Topics
	}
	if in.Homepage != nil {
		change["homepage"] = *in.Homepage
	}
	if in.Listed != nil {
		change["listed"] = *in.Listed
	}
	var v struct {
		Description string   `json:"description"`
		Topics      []string `json:"topics"`
		Homepage    string   `json:"homepage"`
		Listed      bool     `json:"listed"`
	}
	path := base + "/presentation"
	read := ""
	if len(change) == 0 {
		read, err = s.getTagged(ctx, path, &v)
	} else {
		err = staleError(s.call(ifMatch(ctx, in.ETag), http.MethodPatch, path, change, &v), "project_presentation sin campos")
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if read != "" {
		t.line("etag: %s", read)
	}
	t.open()
	t.line("Descripción: %s", t.inline(v.Description, 400))
	t.line("Temas: %s", t.inline(strings.Join(v.Topics, ", "), 500))
	t.line("Web: %s", t.inline(v.Homepage, 250))
	t.close()
	if v.Listed {
		t.line("Sale en la galería.")
	} else {
		t.line("No sale en la galería.")
	}
	return t.finish(), nil
}
