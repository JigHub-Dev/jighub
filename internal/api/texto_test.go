package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

func TestTextoEnLaHistoria(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, lineasJig) // @1 añade «viejo» y @3 lo cambia por «hola»
	base := "/api/v1/projects/acme/abierto/text-history"

	code, obj, _, _ := f.get(base+"?q=viejo&ref=3", "")
	if code != 200 {
		t.Fatalf("%d %v", code, obj)
	}
	changes := obj["changes"].([]any)
	if len(changes) != 2 || obj["stop"] != "start" || obj["next"] != nil {
		t.Fatalf("%v", obj)
	}
	if first := changes[0].(map[string]any); first["effect"] != "removed" || first["motive"] != "cambio secreto" {
		t.Errorf("el más nuevo lo quitó: %v", first)
	}
	if changes[1].(map[string]any)["effect"] != "added" {
		t.Errorf("el primero lo añadió: %v", changes[1])
	}
	for _, q := range []string{"", "?q=ab", "?q=a%0Abc", "?q=viejo&path=../x"} {
		if code, _, _, _ := f.get(base+q, ""); code != 400 {
			t.Errorf("%s: %d, quería 400", q, code)
		}
	}
}

// En un proyecto privado, sin permiso responde como lo que no existe y sin motivos ni código.
func TestTextoEnLaHistoriaEnPrivado(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, lineasJig)
	url := "/api/v1/projects/acme/cerrado/text-history?q=viejo&ref=3"

	code, obj, _, _ := f.get(url, "")
	if code != 404 || obj["changes"] != nil {
		t.Fatalf("anónimo: %d %v", code, obj)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _, h := f.get(url, ana)
	if code != 200 || len(obj["changes"].([]any)) != 2 {
		t.Fatalf("con permiso: %d %v", code, obj)
	}
	if cc := h.Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Errorf("lo privado no se guarda en público: %q", cc)
	}
	sinLeer := f.token(t, f.ana, f.ana, authz.UserRead)
	if code, obj, _, _ := f.get(url, sinLeer); code == 200 || obj["changes"] != nil {
		t.Errorf("un token sin project.read no lo busca: %d %v", code, obj)
	}
}
