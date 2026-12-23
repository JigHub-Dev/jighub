package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Cerrar un hito pasando las abiertas a otro o dejándolas sin hito, y los destinos que no valen.
func TestCerrarHitoPasandoLasAbiertas(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.maintains(t, f.ana, f.pub)
	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment)
	ids := map[string]string{}
	for _, title := range []string{"v1", "v2", "v3"} {
		code, obj, _ := f.send("POST", base+"/milestones", tok, `{"title":"`+title+`"}`)
		if code != 201 {
			t.Fatalf("hito: %d %v", code, obj)
		}
		ids[title] = obj["id"].(string)
	}
	for _, n := range []string{"1", "2"} {
		if code, obj, _ := f.send("POST", base+"/issues", tok, `{"title":"i`+n+`"}`); code != 201 {
			t.Fatalf("abrir: %d %v", code, obj)
		}
		if code, obj, _ := f.send("PATCH", base+"/issues/"+n, tok, `{"milestone":"v1"}`); code != 200 {
			t.Fatalf("poner hito: %d %v", code, obj)
		}
	}
	v1 := base + "/milestones/" + ids["v1"]
	for _, body := range []string{`{"state":"closed","move_open_to":"v1"}`, `{"state":"closed","move_open_to":"no-existe"}`, `{"move_open_to":"v2"}`, `{"state":"open","move_open_to":"v2"}`} {
		if code, obj, _ := f.send("PATCH", v1, tok, body); code != 422 {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}
	code, obj, _ := f.send("PATCH", v1, tok, `{"state":"closed","move_open_to":"v2"}`)
	if code != 200 || obj["state"] != "closed" || obj["open_issues"] != float64(0) {
		t.Fatalf("pasar a v2: %d %v", code, obj)
	}
	v2 := base + "/milestones/" + ids["v2"]
	code, obj, _ = f.send("PATCH", v2, tok, `{"state":"closed","move_open_to":"none"}`)
	if code != 200 || obj["open_issues"] != float64(0) {
		t.Fatalf("sin hito: %d %v", code, obj)
	}
	// A un hito cerrado no se pasa nada.
	if code, obj, _ := f.send("PATCH", base+"/milestones/"+ids["v3"], tok, `{"state":"closed","move_open_to":"v1"}`); code != 422 {
		t.Fatalf("a uno cerrado: %d %v", code, obj)
	}
}
