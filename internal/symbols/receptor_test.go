package symbols

import (
	"strings"
	"testing"
)

func TestReceiverAt(t *testing.T) {
	for _, c := range []struct {
		lang, src  string
		line       int
		typ, value string
		sure       bool
	}{
		{Go, "package a\n\ntype R struct{}\n\nfunc f(r *R) {\n\tr.Buscar()\n}\n", 6, "R", "r", true},
		{Go, "package a\n\nfunc f() {\n\tr := &Repo{}\n\t{\n\t\tr := Otro{}\n\t\tr.Buscar()\n\t}\n}\n", 7, "Otro", "r", true},
		{Go, "package a\n\ntype S struct{ repo *Repo }\n\nfunc (s *S) f() {\n\ts.repo.Buscar()\n}\n", 6, "Repo", "s.repo", true},
		{Go, "package a\n\nfunc NewRepo() (*Repo, error) { return nil, nil }\n\nfunc f() {\n\tr, _ := NewRepo()\n\tr.Buscar()\n}\n", 7, "Repo", "r", true},
		{Go, "package a\n\nfunc f() {\n\tr := NewRepo()\n\tr.Buscar()\n}\n", 5, "Repo", "r", false},
		{Python, "class Repo:\n    def f(self):\n        self.Buscar()\n", 3, "Repo", "self", true},
		{Python, "def f():\n    r = Repo(1)\n    r.Buscar()\n", 3, "Repo", "r", false},
		{TypeScript, "class Repo {\n  f() {\n    this.Buscar()\n  }\n}\n", 3, "Repo", "this", false},
		{Java, "class A {\n  private Repo repo;\n  void f() {\n    repo.Buscar();\n  }\n}\n", 4, "Repo", "repo", false},
		{Rust, "fn f() {\n    Repo::Buscar();\n}\n", 2, "Repo", "Repo", true},
	} {
		r, ok := ReceiverAt(c.lang, []byte(c.src), c.line, "Buscar")
		if !ok || r.Type != c.typ || r.Value != c.value || r.sure != c.sure {
			t.Errorf("%s %q: %+v %v, quería %s %s %v", c.lang, c.src, r, ok, c.value, c.typ, c.sure)
		}
	}
}

// Lo que no se sabe no se adivina, y una entrada hostil no revienta ni tarda.
func TestReceiverAtDoubt(t *testing.T) {
	deep := strings.Repeat("(", 200_000)
	for _, c := range []struct {
		lang, src string
		line      int
	}{
		{Go, "package a\n\nfunc f() {\n\tfabrica().Buscar()\n}\n", 4},
		{Go, "package a\n\nfunc f[T any](v T) {\n\tv.Buscar()\n}\n", 4},
		{Go, "package a\n\nfunc f(a *A, b *B) {\n\ta.Buscar(); b.Buscar()\n}\n", 4},
		{Go, "package a\n\nimport \"net/url\"\n\nfunc f() {\n\turl.Buscar()\n}\n", 6},
		{Go, "package a\n\nfunc f() {\n\ta := b\n\tb := a\n\ta.Buscar()\n}\n", 6},
		{Go, "package a\n\nfunc f() { " + deep, 3},
		{Go, strings.Repeat("{", 500_000), 1},
		{Python, "a.b.Buscar()\n", 1},
		{Python, "r = fabrica()\nr.Buscar()\n", 2},
		{Python, "x.Buscar()" + strings.Repeat(" x.Buscar()", 100_000), 1},
		{JavaScript, "// this.Buscar()\n", 1},
		{C, "r.Buscar();\n", 1},
		{Python, "self.Buscar()\n", 9},
	} {
		if r, ok := ReceiverAt(c.lang, []byte(c.src), c.line, "Buscar"); ok {
			t.Errorf("%s %.60q: no debía saberse, dio %+v", c.lang, c.src, r)
		}
	}
}

func TestMarkReceiver(t *testing.T) {
	defs := []Def{
		{Path: "a/uno.go", Lang: Go, Name: "Buscar", Kind: KindMethod, Scope: "Otro"},
		{Path: "b/x.go", Lang: Go, Name: "Buscar", Kind: KindMethod, Scope: "Repo"},
		{Path: "a/dos.go", Lang: Go, Name: "Buscar", Kind: KindMethod, Scope: "Repo"},
	}
	if !MarkReceiver(defs, "a/yo.go", Receiver{Type: "Repo", sure: true}) || defs[0].Path != "a/dos.go" || defs[0].Match != MatchSure || defs[1].Match != "" || defs[2].Match != "" {
		t.Errorf("tipo local: %+v", defs)
	}
	for i := range defs {
		defs[i].Match = ""
	}
	if !MarkReceiver(defs, "a/yo.go", Receiver{Type: "Repo", Pkg: "mod/b", sure: true}) || defs[0].Path != "b/x.go" || defs[0].Match != MatchPossible {
		t.Errorf("tipo importado: %+v", defs)
	}
	if MarkReceiver(defs, "a/yo.go", Receiver{Type: "Nada"}) {
		t.Error("sin candidatas de ese tipo no se marca")
	}
}
