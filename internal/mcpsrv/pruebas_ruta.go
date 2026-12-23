package mcpsrv

// path_failures: qué pruebas se rompieron al tocar una ruta (internal/api/pruebas_ruta.go).

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

type pathFailuresInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"un archivo o una carpeta del proyecto"`
	textInput
}

func (s *session) pathFailures(ctx context.Context, in pathFailuresInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Attributed int `json:"attributed"`
		Tests      []struct {
			Test    string   `json:"test"`
			Changes []uint64 `json:"changes"`
		} `json:"tests"`
		Limits []string `json:"limits"`
	}
	if err := s.get(ctx, base+"/verification/path-failures?path="+url.QueryEscape(in.Path), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case out.Attributed == 0:
		t.line("jig no tiene roturas atribuidas a ningún cambio: no hay de qué sacar nada.")
	case len(out.Tests) == 0:
		t.line("Ninguna de las %d roturas atribuidas que jig entrega es de un cambio que tocara esa ruta.", out.Attributed)
	default:
		t.open() // los nombres los pone quien escribe las pruebas
		for _, x := range out.Tests {
			txs := make([]string, len(x.Changes))
			for i, tx := range x.Changes {
				txs[i] = "@" + strconv.FormatUint(tx, 10)
			}
			t.line("%s: %s", t.inline(x.Test, 200), strings.Join(txs, " "))
		}
		t.close()
		t.line("La historia de una: test_history. Lo que hacía un cambio: get_review con change.")
	}
	for _, l := range out.Limits {
		t.line("%s", l)
	}
	return t.finish(), nil
}
