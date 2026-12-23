package reemplazo_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/codesearch"
	"jighub/internal/reemplazo"
)

func apply(t *testing.T, o reemplazo.Options, content string) (string, int) {
	t.Helper()
	r, err := reemplazo.Compile(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	out, n, err := r.Apply(context.Background(), content, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return out, n
}

func TestApply(t *testing.T) {
	for _, c := range []struct {
		name    string
		o       reemplazo.Options
		in, out string
		n       int
	}{
		{"tal cual", reemplazo.Options{Find: "a.b", With: "x"}, "a.b axb A.B\n", "x axb A.B\n", 1},
		{"sin mayúsculas", reemplazo.Options{Find: "ab", With: "x", IgnoreCase: true}, "AB ab", "x x", 2},
		{"palabra entera", reemplazo.Options{Find: "id", With: "ID", Word: true}, "id uid id_x id. año id", "ID uid id_x ID. año ID", 3},
		{"conserva CRLF", reemplazo.Options{Find: "uno", With: "1\n2"}, "uno\r\nuno\r\n", "1\r\n2\r\n1\r\n2\r\n", 2},
		{"sin salto final", reemplazo.Options{Find: "a", With: ""}, "a\nba", "\nb", 2},
		{"$ es texto", reemplazo.Options{Find: "x", With: "$1"}, "x", "$1", 1},
		{"lo que no cambia no cuenta", reemplazo.Options{Find: "Ab", With: "Ab", IgnoreCase: true}, "Ab ab", "Ab Ab", 1},
	} {
		if out, n := apply(t, c.o, c.in); out != c.out || n != c.n {
			t.Errorf("%s: %q %d; quiero %q %d", c.name, out, n, c.out, c.n)
		}
	}
}

func TestPatrones(t *testing.T) {
	long := strings.Repeat("a", 17<<10)
	for _, c := range []struct {
		name    string
		o       reemplazo.Options
		in, out string
		n       int
	}{
		{"comodín lo más corto", reemplazo.Options{Mode: reemplazo.ModeWildcard, Find: "f(*)", With: "g($1)"}, "f(1) f(2)\nf(\n)", "g(1) g(2)\nf(\n)", 2},
		{"comodín sin regex", reemplazo.Options{Mode: reemplazo.ModeWildcard, Find: "a.*b", With: "x"}, "a.zzb azzb", "x azzb", 1},
		{"$ suelto y $$", reemplazo.Options{Mode: reemplazo.ModeWildcard, Find: "v=*;", With: "$HOME $$1 $1"}, "v=9;", "$HOME $1 9", 1},
		{"regex con anclas", reemplazo.Options{Mode: reemplazo.ModeRegex, Find: `^(\w+) = 1$`, With: "$1 := 1"}, "a = 1\n b = 1\n", "a := 1\n b = 1\n", 1},
		{"línea larga sin coincidencias", reemplazo.Options{Mode: reemplazo.ModeWildcard, Find: "z*z", With: "y"}, long, long, 0},
	} {
		if out, n := apply(t, c.o, c.in); out != c.out || n != c.n {
			t.Errorf("%s: %q %d; quiero %q %d", c.name, out, n, c.out, c.n)
		}
	}
	for _, o := range []reemplazo.Options{
		{Mode: "otro", Find: "a", With: "b"},
		{Mode: reemplazo.ModeWildcard, Find: "*a", With: "b"},
		{Mode: reemplazo.ModeWildcard, Find: "a*", With: "b"},
		{Mode: reemplazo.ModeWildcard, Find: "a**b", With: "b"},
		{Mode: reemplazo.ModeWildcard, Find: " * ", With: "b"},
		{Mode: reemplazo.ModeWildcard, Find: "a*b*c*d*e*f*g*h*i*j", With: "b"},
		{Mode: reemplazo.ModeWildcard, Find: "a*b", With: "$2"},
		{Mode: reemplazo.ModeWildcard, Find: "a*b", With: strings.Repeat("$1", 21)},
		{Mode: reemplazo.ModeRegex, Find: "(a{100}){10}", With: "b"},
		{Mode: reemplazo.ModeRegex, Find: "(", With: "b"},
	} {
		var bad *reemplazo.Invalid
		if _, err := reemplazo.Compile(context.Background(), o); !errors.As(err, &bad) {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// Con las expresiones regulares apagadas en la instalación, los comodines siguen y las regex no.
func TestRegexApagadas(t *testing.T) {
	codesearch.SetRegexOff(true)
	defer codesearch.SetRegexOff(false)
	var bad *reemplazo.Invalid
	if _, err := reemplazo.Compile(context.Background(), reemplazo.Options{Mode: reemplazo.ModeRegex, Find: "a+", With: "b"}); !errors.As(err, &bad) {
		t.Errorf("regex apagada: %v", err)
	}
	if _, err := reemplazo.Compile(context.Background(), reemplazo.Options{Mode: reemplazo.ModeWildcard, Find: "a*b", With: "c"}); err != nil {
		t.Errorf("comodines: %v", err)
	}
}

func TestSelects(t *testing.T) {
	r, err := reemplazo.Compile(context.Background(), reemplazo.Options{Find: "a", With: "b", Paths: []string{"src/", "*.md"}, Exclude: []string{"**/vendor/**"}})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{"src/a.go": true, "src/x/y.go": true, "docs/a.md": true, "a.go": false, "src/vendor/a.go": false} {
		if r.Selects(path) != want {
			t.Errorf("%s: %v", path, !want)
		}
	}
}

func TestInvalid(t *testing.T) {
	for _, o := range []reemplazo.Options{{}, {Find: "a\nb", With: "x"}, {Find: "a", With: "a"}, {Find: "a", With: "b", Paths: make([]string, 0), Exclude: tooMany()}} {
		var bad *reemplazo.Invalid
		if _, err := reemplazo.Compile(context.Background(), o); !errors.As(err, &bad) {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

func tooMany() []string {
	out := make([]string, reemplazo.MaxGlobs+1)
	for i := range out {
		out[i] = "x"
	}
	return out
}
