package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

// path_authors: a quién preguntar por un archivo o una carpeta. Es GET …/path-authors, con sus permisos.

type pathAuthorsInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Path    string `json:"path" jsonschema:"archivo o carpeta"`
	textInput
}

func (s *session) pathAuthors(ctx context.Context, in pathAuthorsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" {
		return "", errors.New("falta «path», el archivo o la carpeta")
	}
	var d struct {
		Path    string `json:"path"`
		Looked  int    `json:"looked"`
		Authors []struct {
			Agent   string    `json:"agent"`
			Person  string    `json:"person"`
			Changes int       `json:"changes"`
			LastTx  uint64    `json:"last_tx"`
			LastAt  time.Time `json:"last_at"`
		} `json:"authors"`
	}
	if err := s.get(ctx, base+"/path-authors?"+url.Values{"path": {in.Path}}.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Authors) == 0 {
		t.line("Ningún cambio de principal tocó esa ruta (o solo llegó con una importación).")
		return t.finish(), nil
	}
	t.line("Cambios mirados: %d, los más nuevos de la ruta.", d.Looked)
	t.open()
	for _, a := range d.Authors {
		who := t.inline(a.Agent, 80)
		if a.Person != "" && a.Person != a.Agent {
			who += " (de " + t.inline(a.Person, 80) + ")"
		}
		t.line("%s: %d cambio(s), el último @%d (%s)", who, a.Changes, a.LastTx, a.LastAt.UTC().Format(time.DateOnly))
	}
	t.close()
	return t.finish(), nil
}
