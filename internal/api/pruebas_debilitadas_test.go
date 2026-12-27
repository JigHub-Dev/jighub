package api_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

const testsAntes = "package a\n\nimport \"testing\"\n\nfunc TestUno(t *testing.T) {\n\tif uno() != 1 {\n\t\tt.Fatal(\"uno\")\n\t}\n}\n\nfunc TestDos(t *testing.T) {\n\tif dos() != 2 {\n\t\tt.Fatal(\"dos\")\n\t}\n}\n"
const testsDespues = "package a\n\nimport \"testing\"\n\nfunc TestUno(t *testing.T) {\n\tif uno() != 1 {\n\t\tt.Fatal(\"uno\")\n\t}\n}\n"

// Las pruebas debilitadas de un @N, por la API y por jh; a quien no puede leer el proyecto no le llega nada ni se mira en jig.
func TestPruebasDebilitadas(t *testing.T) {
	f := setup(t)
	var leidas atomic.Int32
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "diff":
			leidas.Add(1)
			return map[string]any{"added": 0, "removed": 6, "files": []any{map[string]any{"path": "a_test.go", "op": "modify", "removed": 6}}}, ""
		case "cat":
			leidas.Add(1)
			text := testsDespues
			if args["tx"] == float64(2) {
				text = testsAntes
			}
			return map[string]any{"tx": args["tx"], "path": "a_test.go", "kind": "file", "size": len(text), "total": len(text), "hash": "abc",
				"content": text, "encoding": "utf8", "offset": 0, "eof": true}, ""
		}
		return jigHandler(op, args)
	})
	f.seedTrunk(t, f.priv, 3)
	const ruta = "/api/v1/projects/acme/cerrado/changes/3/weakened-tests"

	fuera, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	for quien, token := range map[string]string{
		"anónimo":           "",
		"de fuera":          f.token(t, fuera, fuera, authz.ProjectRead),
		"sin leer proyecto": f.token(t, f.ana, f.ana, authz.UserRead),
	} {
		code, obj, _, _ := f.get(ruta, token)
		if code == 200 || obj["warnings"] != nil || obj["new_tests"] != nil {
			t.Errorf("%s: %d %v", quien, code, obj)
		}
	}
	if n := leidas.Load(); n != 0 {
		t.Errorf("se preguntó %d veces a jig por quien no puede leer", n)
	}

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	code, obj, _, _ := f.get(ruta, ana)
	list, _ := obj["warnings"].([]any)
	if code != 200 || len(list) != 1 || obj["new_tests"] != float64(0) {
		t.Fatalf("con lectura: %d %v", code, obj)
	}
	if w := list[0].(map[string]any); w["kind"] != "borrada" || w["test"] != "TestDos" || w["path"] != "a_test.go" || w["line_before"] != float64(11) || w["line"] != float64(0) {
		t.Errorf("aviso: %v", w)
	}

	rc, out := jhDe(t, f.servidor(t), ana)("cambio", "pruebas", "acme/cerrado", "@3")
	if rc != 0 || !strings.Contains(out, "prueba borrada: a_test.go (antes en la línea 11) · TestDos") {
		t.Errorf("jh: %d %s", rc, out)
	}
}
