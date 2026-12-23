package mcpsrv

// related_files: qué suele cambiar junto con unos archivos. Es GET …/related-files.

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

type relatedFilesInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Paths   []string `json:"paths" jsonschema:"los archivos que vas a tocar o tocaste (hasta 40); con varios, sale lo que quizá te falta"`
	Ref     any      `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
	textInput
}

func (s *session) relatedFiles(ctx context.Context, in relatedFilesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for _, p := range in.Paths {
		if strings.Trim(p, "/") != "" {
			q.Add("path", p)
		}
	}
	if len(q) == 0 {
		return "", errors.New("falta «paths», las rutas de los archivos")
	}
	ref, err := refArg(in.Ref)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	var d struct {
		Tx      uint64 `json:"tx"`
		Changes int    `json:"changes"`
		Files   []struct {
			Path     string `json:"path"`
			With     string `json:"with"`
			Together int    `json:"together"`
			Of       int    `json:"of"`
		} `json:"files"`
	}
	if err := s.get(ctx, base+"/related-files?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Files) == 0 {
		t.line("Hasta @%d, ningún otro archivo suele cambiar con esos (%d cambio(s) mirados).", d.Tx, d.Changes)
		return t.finish(), nil
	}
	t.line("Suelen cambiar con esos (%d cambios mirados hasta @%d). Mira si tu cambio también debe tocarlos:", d.Changes, d.Tx)
	t.open()
	for _, f := range d.Files {
		t.line("%s  (con %s: %d de %d)", t.path(f.Path), t.path(f.With), f.Together, f.Of)
	}
	t.close()
	return t.finish(), nil
}
