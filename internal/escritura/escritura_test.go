package escritura

import (
	"errors"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

func TestLimitsFor(t *testing.T) {
	jig := jigd.LandLimits{MaxFiles: 5000, MaxBytes: 90 << 20, MaxFileBytes: 10 << 20}
	if l := LimitsFor(jig, true); l.Files != MaxFiles || l.Bytes != MaxTotal || l.FileBytes != MaxTotal {
		t.Fatalf("directo: %+v", l)
	}
	if l := LimitsFor(jig, false); l.FileBytes != proposals.MaxFileBytes {
		t.Fatalf("propuesta: %+v", l)
	}
	if l := LimitsFor(jigd.LandLimits{MaxFiles: 1000, MaxBytes: 3 << 20, MaxFileBytes: 3 << 20}, true); l.Bytes != 3<<20 || l.FileBytes != 3<<20 {
		t.Fatalf("jigd sin blob_put: %+v", l)
	}
}

func TestCheck(t *testing.T) {
	lim := Limits{Files: 3, Bytes: 10, FileBytes: 8}
	ok := func(changes ...Change) *Request { return &Request{Base: 1, Motive: " x ", Changes: changes} }
	code := func(err error) string {
		var no *Refusal
		if !errors.As(err, &no) {
			return ""
		}
		return no.Code
	}
	w := func(p, c string) Change { return Change{Path: p, Content: []byte(c)} }
	del := func(p string) Change { return Change{Path: p, Delete: true} }

	for _, c := range []struct {
		name string
		req  *Request
		want string
	}{
		{"vale", ok(w("a/b.txt", "hola"), del("node_modules/x.js")), ""},
		{"cambio de mayúsculas", ok(del("A.md"), w("a.md", "x")), ""},
		{"dos que solo difieren en mayúsculas", ok(w("A.md", "x"), w("a.md", "x")), "invalid_paths"},
		{"archivo y carpeta", ok(w("a", "x"), w("a/b", "x")), "invalid_paths"},
		{"jig.toml con otras mayúsculas", ok(w("JIG.toml", "x")), "invalid_paths"},
		{"jig.toml dentro", ok(del("sub/jig.toml")), "invalid_paths"},
		{"borrar con espacio", ok(del("a.txt ")), "invalid_paths"},
		{"demasiados", ok(w("a", ""), w("b", ""), w("c", ""), w("d", "")), "too_many_files"},
		{"archivo grande", ok(w("a", "123456789")), "too_large"},
		{"total grande", ok(w("a", "123456"), w("b", "123456")), "too_large"},
		{"nombre de secreto", ok(w("id_rsa", "x")), "possible_secret"},
		{"borrar un secreto", ok(del("id_rsa")), ""},
		{"motivo de dos líneas", &Request{Base: 1, Motive: "a\nb", Changes: []Change{w("a", "x")}}, "invalid"},
		{"sin base", &Request{Motive: "a", Changes: []Change{w("a", "x")}}, "base_required"},
	} {
		if got := code(c.req.Check(lim)); got != c.want {
			t.Errorf("%s: %q, quería %q", c.name, got, c.want)
		}
	}
	allowed := ok(w("id_rsa", "x"))
	allowed.AllowSecrets = []string{"id_rsa"}
	if err := allowed.Check(lim); err != nil {
		t.Errorf("secreto confirmado: %v", err)
	}
}
