package mcpsrv

// related_tests: qué pruebas van con unos archivos. Es GET …/related-tests.

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

type relatedTestsInput struct {
	Project string   `json:"project" jsonschema:"org/proyecto"`
	Paths   []string `json:"paths" jsonschema:"los archivos o carpetas que vas a tocar (hasta 20); un archivo puede no existir todavía"`
	Ref     any      `json:"ref,omitempty" jsonschema:"@N o marcador (verde, v1.0); sin él, la punta"`
	textInput
}

// pathsQuery arma `path` repetido con las rutas que no van vacías.
func pathsQuery(paths []string) url.Values {
	q := url.Values{}
	for _, p := range paths {
		if strings.Trim(p, "/") != "" {
			q.Add("path", p)
		}
	}
	return q
}

func (s *session) relatedTests(ctx context.Context, in relatedTestsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := pathsQuery(in.Paths)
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
		Tx    uint64 `json:"tx"`
		Tests []struct {
			Path string   `json:"path"`
			Why  string   `json:"why"`
			For  []string `json:"for"`
		} `json:"tests"`
		Untested  []string `json:"untested"`
		Truncated bool     `json:"truncated"`
		Partial   bool     `json:"partial"`
	}
	if err := s.get(ctx, base+"/related-tests?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Tests) == 0 && len(d.Untested) == 0 {
		t.line("En @%d no hay código por el que buscar pruebas en esas rutas.", d.Tx)
		return t.finish(), nil
	}
	t.line("Pruebas en @%d, por convención de nombres e importaciones (nada ejecutado):", d.Tx)
	t.open()
	for _, x := range d.Tests {
		var of []string
		for _, p := range x.For {
			of = append(of, t.path(p))
		}
		t.line("%s  (%s: %s)", t.path(x.Path), t.inline(x.Why, 20), strings.Join(of, ", "))
	}
	for _, p := range d.Untested {
		t.line("Sin pruebas halladas: %s", t.path(p))
	}
	t.close()
	if d.Truncated {
		t.line("Hay más de las que van: pregunta por menos archivos a la vez.")
	}
	if d.Partial {
		t.line("No se miró qué importan todas las pruebas: puede faltar alguna de otra carpeta.")
	}
	return t.finish(), nil
}
