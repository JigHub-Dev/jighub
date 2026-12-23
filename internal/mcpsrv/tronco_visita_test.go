package mcpsrv

import (
	"strings"
	"testing"
)

// trunk_news en la tabla de permisos_test.go: solo escribe cuando se pide dar el tronco por visto.
func init() {
	h := herramientas["access_report"] // para tomar la forma de la fila
	h.args = []map[string]any{{"project": "a/b", "mark": true}}
	h.escribe = []string{"POST /api/v1/projects/a/b/trunk/visit"}
	herramientas["trunk_news"] = h
}

func TestNovedadesDelTroncoPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/trunk/visit": `{"last_seen_at":"2026-12-20T10:00:00Z","new_changes":1,"compare_url":"/a/b/comparar/@4..@5","changes":[{"tx":5,"kind":"revert","agent":"zzbot","motive":"zzmotivo"}]}`,
	}, &seen)
	out, err := s.trunkNews(ctx, trunkNewsInput{Project: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"@5 [reversión]", "zzmotivo", "/a/b/comparar/@4..@5"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if len(seen) != 1 {
		t.Errorf("sin mark solo lee: %v", seen)
	}
}

func TestEsperarUnaRutaPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/changes": `{"data":[{"tx":9,"kind":"land","agent":"zzbot","motive":"zzmotivo"},{"tx":3,"kind":"land","agent":"x","motive":"viejo"}]}`,
	}, &seen)
	look, err := s.watchPath("/api/v1/projects/a/b", waitForInput{Path: "src/", Since: "p:5"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := look(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.done, `since="p:9"`) || len(v.detail) != 1 || !strings.Contains(v.detail[0], "zzmotivo") {
		t.Errorf("done=%q detail=%v", v.done, v.detail)
	}
	if len(seen) != 1 || seen[0] != "GET /api/v1/projects/a/b/changes?limit=20&path=src" {
		t.Errorf("pidió %v", seen)
	}
	if _, err := s.watchPath("/api/v1/projects/a/b", waitForInput{Path: "src", Since: "e:1"}); err == nil {
		t.Error("un since de otra espera no vale")
	}
}
