package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// code_size: cuánto pesa el código y sus archivos más grandes. Es GET …/size, con sus permisos.

type codeSizeInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"carpeta; sin ella, todo el proyecto"`
	Limit   int    `json:"limit,omitempty" jsonschema:"cuántos archivos grandes (hasta 100); sin él, 20"`
	textInput
}

func (s *session) codeSize(ctx context.Context, in codeSizeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if p := strings.Trim(in.Path, "/"); p != "" {
		q.Set("path", p)
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	route := base + "/size"
	if len(q) > 0 {
		route += "?" + q.Encode()
	}
	var d struct {
		Tx      uint64 `json:"tx"`
		Files   int64  `json:"files"`
		Bytes   int64  `json:"bytes"`
		Total   int64  `json:"entries_total"`
		Entries []struct {
			Path  string `json:"path"`
			Kind  string `json:"kind"`
			Files int64  `json:"files"`
			Bytes int64  `json:"bytes"`
		} `json:"entries"`
		Largest []struct {
			Path   string `json:"path"`
			Bytes  int64  `json:"bytes"`
			LastTx uint64 `json:"last_tx"`
		} `json:"largest"`
	}
	if err := s.get(ctx, route, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("En @%d: %d archivos, %d bytes.", d.Tx, d.Files, d.Bytes)
	if d.Files == 0 {
		return t.finish(), nil
	}
	t.open()
	t.line("Por carpetas y archivos (de más a menos):")
	for _, e := range d.Entries {
		if e.Kind == "dir" {
			t.line("- %s/: %d bytes en %d archivos", t.path(e.Path), e.Bytes, e.Files)
		} else {
			t.line("- %s: %d bytes", t.path(e.Path), e.Bytes)
		}
	}
	if d.Total > int64(len(d.Entries)) {
		t.line("… y %d más, que pesan menos: entra en una carpeta con path.", d.Total-int64(len(d.Entries)))
	}
	t.line("Archivos más grandes:")
	for _, f := range d.Largest {
		t.line("- %s: %d bytes (@%d)", t.path(f.Path), f.Bytes, f.LastTx)
	}
	t.close()
	return t.finish(), nil
}
