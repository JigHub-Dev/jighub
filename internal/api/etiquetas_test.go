package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestFusionarEtiquetasPorAPI(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.priv, 3)
	base := "/api/v1/projects/acme/cerrado"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)

	for _, body := range []string{`{"name":"fallo","color":"ff0000"}`, `{"name":"defecto","color":"ff0000"}`} {
		if code, obj, _ := f.send("POST", base+"/labels", tok, body); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	for _, path := range []string{"/changes/1/labels/fallo", "/changes/2/labels/fallo"} {
		if code, obj, _ := f.send("PUT", base+path, tok, ""); code != 204 {
			t.Fatalf("etiquetar: %d %v", code, obj)
		}
	}
	const merge = "/labels/fallo/merge"
	if code, _, _ := f.send("POST", base+merge, land, `{"into":"defecto","confirm_uses":2}`); code != 403 {
		t.Fatalf("sin project.settings: %d", code)
	}
	uses := func(obj map[string]any) any {
		e, _ := obj["error"].(map[string]any)
		d, _ := e["details"].(map[string]any)
		return d["uses"]
	}
	// Sin confirmación y con un recuento que no es: dice cuántos son y no cambia nada.
	if code, obj, _ := f.send("POST", base+merge, tok, `{"into":"defecto"}`); code != 422 || uses(obj) != float64(2) {
		t.Fatalf("sin confirmar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+merge, tok, `{"into":"defecto","confirm_uses":1}`); code != 409 || uses(obj) != float64(2) {
		t.Fatalf("otro recuento: %d %v", code, obj)
	}
	usesOf := func(name string) (any, bool) {
		_, _, list := f.send("GET", base+"/labels", tok, "")
		for _, raw := range list {
			if l := raw.(map[string]any); l["name"] == name {
				return l["uses"], true
			}
		}
		return nil, false
	}
	if n, ok := usesOf("fallo"); !ok || n != float64(2) {
		t.Fatalf("debía seguir: %v %v", n, ok)
	}
	if code, _, _ := f.send("POST", base+"/labels/bug/merge", tok, `{"into":"defecto","confirm_uses":0}`); code != 422 {
		t.Fatalf("una de la organización no se fusiona: %d", code)
	}
	code, obj, _ := f.send("POST", base+merge, tok, `{"into":"Defecto","confirm_uses":2}`)
	if code != 200 || obj["changes"] != float64(2) || obj["into"] != "defecto" {
		t.Fatalf("fusionar: %d %v", code, obj)
	}
	if _, ok := usesOf("fallo"); ok {
		t.Fatal("la de origen debía desaparecer")
	}
	if code, obj, _ := f.send("POST", base+"/labels/defaults", tok, ""); code != 200 {
		t.Fatalf("añadir las que faltan: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/labels/defaults", land, ""); code != 403 {
		t.Fatalf("añadir sin project.settings: %d", code)
	}
}
