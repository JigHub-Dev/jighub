package reglaclaves

import (
	"encoding/json"
	"strings"
	"testing"
)

// Sin el dato, con un error o con algo que no se entiende vale `today`; `none` solo deja la retención de ajustes y
// `jig.toml` manda lo escrito.
func TestLaReglaDeProjectInfo(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", "[1]", `{"error":"jig.toml inválido: [scan]"}`, `{"source":"otra","env":"off"}`,
		`{"source":"today","env":"block","keys":"block","keys_content":"off"}`} {
		r := Parse(json.RawMessage(raw))
		if !r.Blocks("web/.env") || !r.Blocks("k/a.pem") || !r.AsksName("secrets.json") || !r.AsksContent("a.go") || !r.Holds() {
			t.Errorf("%q no quedó como today: %+v", raw, r)
		}
	}
	r := Parse(json.RawMessage(`{"source":"none"}`))
	if r.Blocks(".env") || r.Blocks("a.pem") || r.AsksName("secrets.json") || r.AsksContent("a.go") || !r.Holds() || r.Strict() {
		t.Errorf("none: %+v", r)
	}
	r = Parse(json.RawMessage(`{"source":"jig.toml","env":"warn","keys":"block","keys_content":"block","out":["interno/**"],
		"allow":[{"class":"keys","path":"tests/**","value":null},{"class":"keys","path":"b/*","value":"^X"},{"class":"keys","path":"**","value":"(?=no)"}]}`))
	for p, want := range map[string]bool{".env": false, "a.pem": true, "b/a.pem": true, "tests/a.pem": false, "interno/x.md": true, "x.md": false} {
		if r.Blocks(p) != want {
			t.Errorf("Blocks(%q) = %v", p, !want)
		}
	}
	if r.AsksContent("tests/a.go") || !r.AsksContent("a.go") || r.Holds() || !r.Strict() {
		t.Errorf("jig.toml: %+v", r)
	}
	if ex := r.Except("b/a.go"); ex == nil || !ex("X1") || ex("Y1") || r.Except("a.go") != nil || !strings.Contains(r.Note(), "n.º 3") {
		t.Errorf("value: %q", r.Note())
	}
	since := func(string) []byte { return []byte("antes") }
	if r.Old("a.go") != nil || r.Since(since).Old("a.go") == nil || Today().Since(since).Old("a.go") == nil {
		t.Error("lo de antes se mira cuando se sabe")
	}
	if c := r.Confirm("a.go", "secrets.json"); !c.AsksContent("a.go") || c.AsksName("secrets.json") || Today().Confirm("a.go").AsksContent("a.go") {
		t.Errorf("confirmar: %+v", c)
	}
}
