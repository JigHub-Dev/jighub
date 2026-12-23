package mcpsrv

// project_languages: en qué está escrito un proyecto o una carpeta. Es GET …/languages, con sus permisos.

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type projectLanguagesInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"carpeta; sin ella, el proyecto entero"`
	Ref     any    `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
}

func registerProjectLanguages(srv *mcp.Server, s *session) {
	add(srv, "project_languages", "Lenguajes de un proyecto", "En qué lenguajes está escrito un proyecto o una carpeta (bytes, archivos y porcentaje). Sirve para situarte antes de leer código.", true, s.projectLanguages)
}

func (s *session) projectLanguages(ctx context.Context, in projectLanguagesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	var d struct {
		Tx        uint64 `json:"tx"`
		Languages []struct {
			Name    string  `json:"name"`
			Files   int     `json:"files"`
			Percent float64 `json:"percent"`
		} `json:"languages"`
	}
	if err := s.get(ctx, base+"/languages?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Languages) == 0 {
		t.line("En @%d no hay código que repartir por lenguajes ahí.", d.Tx)
		return t.finish(), nil
	}
	t.line("Lenguajes en @%d:", d.Tx)
	t.open()
	for _, l := range d.Languages {
		t.line("- %s: %.1f %% (%d archivo(s))", t.inline(l.Name, 80), l.Percent, l.Files)
	}
	t.close()
	return t.finish(), nil
}
