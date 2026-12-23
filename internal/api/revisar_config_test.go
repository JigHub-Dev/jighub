package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestRevisarConfiguracionAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{".jighub/welcome.md": "hola", ".editorconfig": "[*]\nindent_style = tabs\n", "a.go": "package a\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/config-check", token, "")
	if code != 200 || obj["tx"] != float64(1) {
		t.Fatalf("%d %v", code, obj)
	}
	var got []string
	for _, x := range obj["problems"].([]any) {
		m := x.(map[string]any)
		got = append(got, m["path"].(string)+" "+m["message"].(string))
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{".jighub/welcome.md jighub no lee este archivo", ".editorconfig indent_style"} {
		if !strings.Contains(all, want) {
			t.Errorf("falta %q en:\n%s", want, all)
		}
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/config-check", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("un privado ajeno no existe: %d", code)
	}
}
