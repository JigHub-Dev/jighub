package issueload

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/md"
)

func testRefs() refs {
	return refs{org: "equipo", project: "jighub",
		item: func(n uint64) bool { return n == 1 || n == 2 },
		land: func(n uint64) bool { return n == 7 }}
}

func TestReescribirDejaSoloLoQueAquiEsLoMismo(t *testing.T) {
	cases := []struct{ in, want string }{
		{"arregla #1", "arregla #1"},
		{"ver jighub#2 y equipo/jighub#2", "ver #2 y #2"},
		{"entró en @7 y en jighub@7", "entró en @7 y en @7"},
		{"fixes #9", `fixes \#9`},
		{"el @8", `el \@8`},
		{"ver otro#1 y ajena/jighub#1", `ver otro\#1 y ajena/jighub\#1`},
		{"hola @ana", `hola \@ana`},
		{"cuando esté @verde", "cuando esté @verde"},
		{"`#9` y [@ana](https://ejemplo.com)", "`#9` y [@ana](https://ejemplo.com)"},
		{`ya escapado \#9`, `ya escapado \#9`},
	}
	for _, c := range cases {
		got, _, err := testRefs().rewrite(context.Background(), c.in)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%q = %q, quería %q", c.in, got, c.want)
		}
	}
}

// Sea cual sea el texto, de lo reescrito no sale ninguna referencia que no valga.
func TestReescribirNoDejaReferenciasSueltas(t *testing.T) {
	r := testRefs()
	for _, in := range []string{
		`\\#9`, `\\\@ana`, "> - **@ana** #9", "| @ana | otro@3 |\n|---|---|\n| #9 | x |", "<b>@ana</b> #9", "@ana@ana#9",
		"# @ana #9", "- [ ] otro#4 @7 @8", strings.Repeat("#9 ", 500),
	} {
		out, _, err := r.rewrite(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		found, err := md.Locate(context.Background(), out)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			if !r.keeps(f.Token) {
				t.Errorf("%q dejó %q en %q", in, f.Token.Raw, out)
			}
		}
	}
}

func TestDosNombresDistintosNoSeFunden(t *testing.T) {
	if a, b := name("José"), name("Josè"); a == b || !strings.HasPrefix(a, "Jos-") {
		t.Errorf("%q %q", a, b)
	}
	long := strings.Repeat("a", 70)
	if name(long+"1") == name(long+"2") {
		t.Error("dos nombres largos quedan iguales")
	}
	for _, s := range []string{"ana", "José", long, "Иван"} {
		if got := name(s); got != name(Prefix+got) || len(got) > 64 {
			t.Errorf("%q: %q", s, got)
		}
	}
}
