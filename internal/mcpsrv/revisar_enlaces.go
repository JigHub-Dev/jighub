package mcpsrv

// check_doc_links: los enlaces rotos de la documentación del repositorio. Es GET …/link-check, con sus permisos.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type checkDocLinksInput struct {
	textInput
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Ref       uint64 `json:"ref,omitempty" jsonschema:"N del cambio @N; sin él, la punta"`
	restInput        // corte.go
}

func registerCheckDocLinks(srv *mcp.Server, s *session) {
	add(srv, "check_doc_links", "Enlaces rotos de la documentación", "Enlaces relativos rotos en los .md del repositorio. Úsala tras mover o borrar archivos. Para la wiki, wiki_broken_links.", true, s.checkDocLinks)
}

func (s *session) checkDocLinks(ctx context.Context, in checkDocLinksInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/link-check"
	if in.Ref > 0 {
		path += "?ref=" + strconv.FormatUint(in.Ref, 10)
	}
	var d struct {
		Tx      uint64 `json:"tx"`
		Checked int    `json:"checked"`
		Total   int    `json:"total"`
		Broken  []struct {
			Path       string `json:"path"`
			Line       int    `json:"line"`
			Target     string `json:"target"`
			Suggestion string `json:"suggestion"`
			Section    bool   `json:"section"`
		} `json:"broken"`
		Truncated bool `json:"truncated"`
		Unread    bool `json:"unread"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Broken) == 0 {
		t.line("En @%d no hay enlaces rotos (%d de %d documentos mirados).", d.Tx, d.Checked, d.Total)
	} else {
		t.line("En @%d hay %d enlace(s) rotos (%d de %d documentos mirados):", d.Tx, len(d.Broken), d.Checked, d.Total)
	}
	t.open()
	for _, b := range d.Broken {
		hint := ""
		if b.Suggestion != "" {
			hint = " (¿" + t.path(b.Suggestion) + "?)"
		}
		if b.Section {
			hint = " (el archivo está; no tiene esa sección)"
		}
		t.line("- %s:%d: %s%s", t.path(b.Path), b.Line, t.inline(b.Target, 200), hint)
	}
	t.close()
	if len(d.Broken) > 0 {
		t.line("Se arreglan con write_files y edits (old: el enlace tal como está escrito en esa línea), sin reenviar el archivo.")
	}
	if d.Truncated {
		t.line("Quedó sin mirar una parte: arregla estos y vuelve a mirar.")
	}
	if d.Unread {
		t.line("Algún documento no se pudo leer ahora: vuelve a intentarlo.")
	}
	return t.finish(), nil
}
