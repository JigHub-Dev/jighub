package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// hot_files: los archivos que más cambian. Es GET …/most-changed, con sus permisos.

type hotFilesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"carpeta; sin ella, todo el proyecto"`
	Days    int    `json:"days,omitempty" jsonschema:"la ventana en días (hasta 365); sin él, 30"`
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántos archivos (hasta 100); sin él, 20"`
	textInput
}

func (s *session) hotFiles(ctx context.Context, in hotFilesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if p := strings.Trim(in.Path, "/"); p != "" {
		q.Set("path", p)
	}
	if in.Days > 0 {
		q.Set("days", strconv.Itoa(in.Days))
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	route := base + "/most-changed"
	if len(q) > 0 {
		route += "?" + q.Encode()
	}
	var d struct {
		Tx    uint64 `json:"tx"`
		Days  int    `json:"days"`
		Files []struct {
			Path    string `json:"path"`
			Changes int    `json:"changes"`
			Agents  int    `json:"agents"`
			Reverts int    `json:"reverts"`
			LastTx  uint64 `json:"last_tx"`
		} `json:"files"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, route, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Files) == 0 {
		t.line("Nada cambió ahí en %d días.", d.Days)
		return t.finish(), nil
	}
	t.line("Lo que más cambió en %d días, hasta @%d:", d.Days, d.Tx)
	t.open()
	for _, f := range d.Files {
		t.line("- %s: %d cambios, %d agente(s), %d reversión(es), el último @%d", t.path(f.Path), f.Changes, f.Agents, f.Reverts, f.LastTx)
	}
	t.close()
	if d.Truncated {
		if len(d.Files) < 100 {
			t.line("Hay más: salen los %d que más cambian. Con limit ves hasta 100.", len(d.Files))
		} else {
			t.line("Hay más: salen los %d que más cambian. Acota con path.", len(d.Files))
		}
	}
	return t.finish(), nil
}
