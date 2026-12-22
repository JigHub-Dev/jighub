package md

import (
	"context"
	"testing"
)

func TestMencionDeEquipo(t *testing.T) {
	for text, want := range map[string]string{
		"hola @acme/backend.":       "mention:acme/backend",
		"@Acme/Back-End, mirad":     "mention:acme/back-end",
		"instala @types/node/fs":    "mention:types",
		"ver @acme/archivo.go":      "mention:acme",
		"@acme/ equipo":             "mention:acme",
		"`@acme/backend` en código": "",
	} {
		toks, err := Tokens(context.Background(), []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(toks) > 0 {
			got = toks[0].Key()
		}
		if got != want {
			t.Errorf("%q: %q, quería %q", text, got, want)
		}
	}
}
