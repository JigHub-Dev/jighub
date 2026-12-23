package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// Lo que no contesta JSON no llega vacío: el texto va en content y lo que no es texto es un error que dice qué hacer.
func TestLecturasJuntasCrudas(t *testing.T) {
	f := setup(t)
	// jigd de mentira manda el texto en JSON y no sabe dar bytes sueltos: el binario lo contesta la puerta de dentro.
	f.a.SetBatchDispatch(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("path") == "foto.bin" {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0xff, 0xfe, 0})
			return
		}
		f.a.ServeHTTP(w, r)
	}))
	code := "package main\n\n// a <b> & c\n"
	files := map[string]string{"main.go": code, "datos.json": "{\"body\": 1}\n", "vacio.txt": "",
		"grande.txt": strings.Repeat("x", 70<<10)}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	const file = "/projects/acme/abierto/file?path="
	gets := []string{file + "main.go&format=raw", file + "datos.json&format=raw", file + "vacio.txt&format=raw",
		file + "main.go&format=sha256", file + "foto.bin&format=raw", file + "grande.txt&format=raw"}
	status, obj, _ := f.send("GET", "/api/v1/batch?"+url.Values{"get": gets}.Encode(), f.token(t, f.ana, f.ana, authz.ProjectRead), "")
	if status != 200 || obj["truncated"] != true {
		t.Fatalf("%d %v", status, obj)
	}
	var items []map[string]any
	for _, x := range obj["results"].([]any) {
		items = append(items, x.(map[string]any))
	}
	body := func(i int) map[string]any {
		b, ok := items[i]["body"].(map[string]any)
		if !ok {
			t.Fatalf("%s sin cuerpo: %v", gets[i], items[i])
		}
		return b
	}
	for i, want := range []string{code, files["datos.json"], ""} {
		if b := body(i); b["content"] != want || b["encoding"] != "utf-8" || b["path"] == nil {
			t.Errorf("%s: %v", gets[i], b)
		}
	}
	if s, _ := body(3)["content"].(string); !strings.HasSuffix(s, "  main.go\n") {
		t.Errorf("sha256: %q", s)
	}
	if e, _ := body(4)["error"].(map[string]any); items[4]["status"] != float64(422) || e["code"] != "not_text" {
		t.Errorf("binario: %v", items[4])
	}
	if items[5]["skipped"] != "no_cabe" || items[5]["body"] != nil {
		t.Errorf("grande: %v", items[5])
	}
}
