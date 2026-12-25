package reglaclaves

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// sinFicha es un jig que no contesta `project_info`.
type sinFicha struct{}

func (sinFicha) ProjectInfo(context.Context, string) (jigd.Info, error) {
	return jigd.Info{}, errors.New("jig no contesta")
}

// Sin `[scan]`, sin el dato o sin poder preguntar nada frena, salvo la retención de ajustes (tampoco con el `today` que aún
// dice un motor anterior); si jig.toml no se puede leer frena entero; con `jig.toml` manda lo escrito.
func TestLaReglaDeProjectInfo(t *testing.T) {
	full := Parse(json.RawMessage(`{"error":"jig.toml inválido: [scan]"}`))
	if !full.Blocks("web/.env") || !full.Blocks("k/a.pem") || !full.AsksName("secrets.json") || !full.AsksContent("a.go") || !full.Holds() {
		t.Errorf("con jig.toml ilegible no frena entero: %+v", full)
	}
	quiet := map[string]Rule{
		"sin poder preguntar": For(context.Background(), sinFicha{}, "p"),
		"cliente nulo":        For(context.Background(), (*jigd.Client)(nil), "p"),
	}
	for _, raw := range []string{"", "null", "{}", "[1]", `{"source":"none"}`, `{"source":"today","env":"block","keys":"block","keys_content":"off"}`,
		`{"source":"otra","env":"block","keys":"block"}`} {
		quiet[raw] = Parse(json.RawMessage(raw))
	}
	for name, r := range quiet {
		if r.Blocks(".env") || r.Blocks("a.pem") || r.AsksName("secrets.json") || r.AsksContent("a.go") || !r.Holds() || r.Strict() {
			t.Errorf("%q tenía que no frenar: %+v", name, r)
		}
	}
	r := Parse(json.RawMessage(`{"source":"jig.toml","env":"warn","keys":"block","keys_content":"block","out":["interno/**"],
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
	if r.Old("a.go") != nil || r.Since(since).Old("a.go") == nil || Full().Since(since).Old("a.go") == nil {
		t.Error("lo de antes se mira cuando se sabe")
	}
	if c := r.Confirm("a.go", "secrets.json"); !c.AsksContent("a.go") || c.AsksName("secrets.json") || Full().Confirm("a.go").AsksContent("a.go") {
		t.Errorf("confirmar: %+v", c)
	}
}
