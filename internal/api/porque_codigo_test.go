package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Sin lectura, «por qué» contesta 404 como si el proyecto no existiera; con ella, distingue lo mal escrito de lo que no está.
func TestPorQueDelCodigo(t *testing.T) {
	n := nadaQueVer(t)
	f := n.fixture
	const base = "/api/v1/projects/acme/cerrado/why"
	for _, who := range n.blind {
		code, obj, _, _ := f.get(base+"?path=secreto.go", who.token)
		if code != 404 && !(who.token == "" && code == 401) {
			t.Errorf("%s: %d %v", who.who, code, obj)
		}
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _, _ := f.get(base+"?path=secreto.go&lines=1-3", tok)
	if code != 200 || obj["at"] != "@2" || obj["from_line"] != float64(1) || obj["to_line"] != float64(3) {
		t.Fatalf("con lectura: %d %v", code, obj)
	}
	for query, want := range map[string]int{
		"path=secreto.go&lines=tres":   422,
		"path=secreto.go&lines=900":    422,
		"path=secreto.go&symbol=Falta": 404,
		"path=falta.go":                404,
	} {
		if code, obj, _, _ := f.get(base+"?"+query, tok); code != want {
			t.Errorf("%s: %d, se esperaba %d: %v", query, code, want, obj)
		}
	}
}
