package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestSimbolosLlamadasYLecturaAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "cerrado", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"a.go": "package a\n\n// Run corre.\nfunc Run() {}\n\nfunc Main() {\n\tRun()\n}\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	get := func(route string) (int, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/projects/acme/cerrado/"+route, token, "")
		return code, obj
	}
	first := func(obj map[string]any, key string) map[string]any {
		list, _ := obj[key].([]any)
		if len(list) == 0 {
			t.Fatalf("sin %s: %v", key, obj)
		}
		m, _ := list[0].(map[string]any)
		return m
	}

	code, obj := get("symbols/calls?name=Run")
	if x := first(obj, "calls"); code != 200 || x["name"] != "Main" || x["certainty"] != "sure" {
		t.Errorf("quién llama: %d %v", code, obj)
	}
	code, obj = get("symbols/calls?name=Main&direction=callees")
	if x := first(obj, "calls"); code != 200 || x["name"] != "Run" {
		t.Errorf("a qué llama: %d %v", code, obj)
	}
	code, obj = get("symbols/source?path=a.go&name=Run")
	x := first(obj, "matches")
	if text, _ := x["text"].(string); code != 200 || !strings.HasPrefix(text, "// Run corre.") || strings.Contains(text, "Main") {
		t.Errorf("solo la función: %d %v", code, obj)
	}
	if code, obj = get("symbols/source?path=a.go&name=Nada"); code != 404 {
		t.Errorf("lo que no está: %d %v", code, obj)
	}
	if code, obj = get("symbols/calls?name=Run&direction=arriba"); code != 400 {
		t.Errorf("sentido inventado: %d %v", code, obj)
	}
}
