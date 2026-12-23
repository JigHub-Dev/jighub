package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// Topes y entradas de las llamadas y de la lectura de una función; las claves tapadas en las dos; y quien llama desde otro
// proyecto no sale, aunque su índice ya esté en la base y los dos vayan por el mismo @N.
func TestSimbolosLlamadasLimitesAPI(t *testing.T) {
	f := setup(t)
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	key := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36] // a trozos para que no sea una clave en el repositorio
	repo := func(project string, files map[string]string) {
		fj := fakejigd.New(t, fakejigd.Repo{Project: project, Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
		// Otro jig de pruebas pide otra API: SetTools registra las rutas y solo se llama una vez.
		f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com"})
		f.h = f.a
		f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	}

	repo("abierto", map[string]string{"fuera.go": "package a\n\nfunc DeFuera() {\n\tRun()\n}\n\nfunc Run() {}\n"})
	code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/symbols/calls?name=Run", token, "")
	if b, _ := json.Marshal(obj); code != 200 || !strings.Contains(string(b), "DeFuera") {
		t.Fatalf("el otro proyecto queda indexado: %d %s", code, b)
	}

	repo("cerrado", map[string]string{
		"a.go":      "package a\n\n// Run usa " + key + "\nfunc Run() {}\n\nfunc Main() {\n\tRun(); use(\"" + key + "\")\n}\n",
		"LEEME.md":  "# Run\n",
		"grande.go": "package a\n" + strings.Repeat("// relleno\n", 100_000),
	})
	for _, c := range []struct {
		name, route string
		code        int
		errCode     string
		has         []string
		lacks       []string
	}{
		{"la función, tapada", "symbols/source?path=a.go&name=Run", 200, "", []string{"// Run usa ••••••"}, []string{key[4:]}},
		{"la línea que llama, tapada", "symbols/calls?name=Run", 200, "", []string{"Main", "••••••"}, []string{key[4:], "DeFuera", "fuera.go"}},
		{"el archivo entero va tal cual", "file?path=a.go", 200, "", []string{key}, nil},
		{"sin path", "symbols/source?name=Run", 400, "invalid_request", nil, nil},
		{"path que sale del árbol", "symbols/source?path=../a.go&name=Run", 400, "invalid_request", nil, nil},
		{"path que sale del árbol en llamadas", "symbols/calls?path=../a.go&name=Run", 400, "invalid_request", nil, nil},
		{"nombre que no es identificador", "symbols/source?path=a.go&name=Run()", 400, "invalid_request", nil, nil},
		{"lenguaje que no se entiende", "symbols/source?path=LEEME.md&name=Run", 422, "unsupported", nil, nil},
		{"archivo de más de 1 MiB", "symbols/source?path=grande.go&name=Run", 422, "too_large", nil, nil},
		{"@N que no existe", "symbols/source?path=a.go&name=Run&ref=99", 404, "not_found", nil, nil},
		{"@N que no existe en llamadas", "symbols/calls?name=Run&ref=99", 404, "not_found", nil, nil},
	} {
		code, obj, _ := f.send("GET", "/api/v1/projects/acme/cerrado/"+c.route, token, "")
		b, _ := json.Marshal(obj)
		e, _ := obj["error"].(map[string]any)
		got, _ := e["code"].(string)
		if code != c.code || got != c.errCode {
			t.Errorf("%s: %d %s", c.name, code, b)
			continue
		}
		for _, s := range c.has {
			if !strings.Contains(string(b), s) {
				t.Errorf("%s: falta %q en %s", c.name, s, b)
			}
		}
		for _, s := range c.lacks {
			if strings.Contains(string(b), s) {
				t.Errorf("%s: sobra %q en %s", c.name, s, b)
			}
		}
	}
}
