package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestArchivosQueCambianJuntos(t *testing.T) {
	f := setup(t)
	v := func(files map[string]string) fakejigd.Version {
		return fakejigd.Version{Agent: "ana", Motive: "m", Task: "t", Files: files}
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "cerrado", Versions: []fakejigd.Version{
		v(map[string]string{"a.go": "1", "a_test.go": "1", "b.go": "1"}),
		v(map[string]string{"a.go": "2", "a_test.go": "2", "b.go": "2"}),
		v(map[string]string{"a.go": "3", "a_test.go": "3", "b.go": "2"}),
	}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	url := "/api/v1/projects/acme/cerrado/related-files?path=a.go"
	code, obj, _ := f.send("GET", url, f.token(t, f.ana, f.ana, authz.ProjectRead), "")
	if code != 200 || obj["changes"].(float64) != 3 {
		t.Fatalf("%d %v", code, obj)
	}
	files := obj["files"].([]any)
	first := files[0].(map[string]any)
	if len(files) != 2 || first["path"] != "a_test.go" || first["together"].(float64) != 3 {
		t.Fatalf("juntos: %v", files)
	}
	if code, _, _ := f.send("GET", url, f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("sin acceso: %d", code)
	}
}
