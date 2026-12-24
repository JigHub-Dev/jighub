package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

// deleted_files: qué archivos ya no están y por qué. Es GET …/deleted-files, con sus permisos.

type deletedFilesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"carpeta o archivo; sin él, todo el proyecto"`
	Query   string `json:"query,omitempty" jsonschema:"solo las rutas que contienen esto, para encontrar un archivo que ya no está"`
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántos como mucho (hasta 100); sin él, 30"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"el que dio la respuesta anterior, para seguir"`
	textInput
}

func (s *session) deletedFiles(ctx context.Context, in deletedFilesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if p := strings.Trim(in.Path, "/"); p != "" {
		q.Set("path", p)
	}
	if v := strings.TrimSpace(in.Query); v != "" {
		q.Set("q", v)
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	route := base + "/deleted-files"
	if len(q) > 0 {
		route += "?" + q.Encode()
	}
	var d struct {
		Data []struct {
			Path    string `json:"path"`
			Tx      uint64 `json:"tx"`
			LastRef uint64 `json:"last_ref"`
			Agent   string `json:"agent"`
			Motive  string `json:"motive"`
			MovedTo string `json:"moved_to"`
			firmado.Otros
		} `json:"data"`
		NextCursor string `json:"next_cursor"`
	}
	if err := s.get(ctx, route, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay archivos borrados ahí (en principal).")
		return t.finish(), nil
	}
	t.line("Para leer uno como estaba: read_file con ref igual al @N que dice «estaba en».")
	t.open()
	for _, f := range d.Data {
		moved := ""
		if f.MovedTo != "" {
			moved = ", movido a " + t.path(f.MovedTo)
		}
		t.line("- %s: borrado en @%d%s, estaba en @%d. %s: %s", t.path(f.Path), f.Tx, moved, f.LastRef, t.inline(f.Junto(f.Agent), 200), t.inline(f.Motive, 200))
	}
	t.close()
	if d.NextCursor != "" {
		t.line("Sigue con cursor=%s.", t.inline(d.NextCursor, 200))
	}
	return t.finish(), nil
}
