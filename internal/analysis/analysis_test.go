package analysis

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRutasQueNoSalenDelProyecto(t *testing.T) {
	for _, c := range []struct {
		raw, strip, want string
		uri              bool
	}{
		{"src/a.go", "", "src/a.go", true},
		{"./src/a.go", "", "src/a.go", false},
		{"file:///home/ci/repo/src/a%20b.go", "file:///home/ci/repo/", "src/a b.go", true},
		{"/home/ci/repo/a.go", "/home/ci/repo", "a.go", false},
		{"/home/ci/repository/a.go", "/home/ci/repo", "", false},
		{"github.com/x/y/a.go", "github.com/x/y/", "a.go", false},
		{"../a.go", "", "", false},
		{"a/../../b", "", "", false},
		{"%2e%2e/secreto", "", "", true},
		{"%2Fetc/passwd", "", "", true},
		{"/etc/passwd", "", "", false},
		{"file:///etc/passwd", "", "", true},
		{"javascript:alert(1)", "", "", true},
		{"C:/x.go", "", "", false},
		{`a\b.go`, "", "", false},
		{"a\x00b", "", "", false},
		{"a\u202egp.exe", "", "", false},
		{".", "", "", false},
		{strings.Repeat("a", MaxPath+1), "", "", false},
	} {
		if got := cleanPath(c.raw, c.strip, c.uri); got != c.want {
			t.Errorf("cleanPath(%q, %q) = %q, se esperaba %q", c.raw, c.strip, got, c.want)
		}
	}
}

func TestEnlacesYTexto(t *testing.T) {
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,x", "//otro.example", "https://a@b.example", "https://", "http://x y"} {
		if got := link(bad); got != "" {
			t.Errorf("link(%q) = %q", bad, got)
		}
	}
	if link("https://example.com/r?id=1") == "" {
		t.Error("un enlace bueno se perdió")
	}
	if got := block("a\x07\u200bb\u202e\nc", 10); got != "ab\nc" {
		t.Errorf("block = %q", got)
	}
	if got := line("abcdef\ng", 4); got != "abcd" {
		t.Errorf("line = %q", got)
	}
}

func TestSARIF(t *testing.T) {
	const doc = `{"runs":[{"results":[
	 {"ruleIndex":0,"message":{"id":"m","arguments":["x"]},"locations":[{"physicalLocation":{"artifactLocation":{"index":0},"region":{"startLine":2,"endLine":4}}}]},
	 {"ruleId":"R2","message":{"text":"<b>hola</b>"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"../fuera"}}}]},
	 {"ruleId":"R2","kind":"pass","message":{"text":"bien"}},
	 {"ruleId":"R2","suppressions":[{"kind":"inSource"}],"message":{"text":"callado"}}
	],"artifacts":[{"location":{"uri":"p/q.go"}}],
	"tool":{"driver":{"name":"lint","rules":[{"id":"R1","messageStrings":{"m":{"text":"falta {0}"}},"defaultConfiguration":{"level":"error"},
	"helpUri":"javascript:alert(1)","properties":{"tags":["security"],"security-severity":"7.5"}}]}}}],"version":"2.1.0"}`
	tools, err := ParseSARIF(strings.NewReader(doc), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "lint" || len(tools[0].Results) != 2 || tools[0].Unplaced != 1 {
		t.Fatalf("%+v", tools)
	}
	a, b := tools[0].Results[0], tools[0].Results[1]
	if a.RuleID != "R1" || a.Message != "falta x" || a.Path != "p/q.go" || a.Line != 2 || a.EndLine != 4 || a.Severity != "high" || !a.Security || a.HelpURL != "" || a.Level != "error" {
		t.Errorf("%+v", a)
	}
	if b.Message != "<b>hola</b>" || b.Path != "" || b.Line != 0 || b.Level != "warning" || b.Fingerprint == a.Fingerprint {
		t.Errorf("%+v", b)
	}
}

func TestSARIFHostil(t *testing.T) {
	for name, doc := range map[string]string{
		"sin results":  `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x"}}}]}`,
		"results null": `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x"}},"results":null}]}`,
		"sin runs":     `{"version":"2.1.0","runs":[]}`,
		"cortado":      `{"version":"2.1.0","runs":[{`,
		"no es json":   `hola`,
	} {
		var fe *FormatError
		if _, err := ParseSARIF(strings.NewReader(doc), ""); !errors.As(err, &fe) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, doc := range map[string]string{
		"anidado":     `{"x":` + strings.Repeat("[", MaxDepth+1),
		"cadena":      `{"x":"` + strings.Repeat("a", MaxString+1) + `"}`,
		"documento":   `{"x":[` + strings.Repeat(" ", MaxRaw) + `]}`,
		"muchos runs": `{"version":"2.1.0","runs":[` + strings.Repeat(`{"tool":{"driver":{"name":"x"}},"results":[]},`, MaxRuns) + `{}]}`,
	} {
		if _, err := ParseSARIF(strings.NewReader(doc), ""); !errors.Is(err, ErrTooBig) {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x"}},"results":[` +
		strings.Repeat(`{"message":{"text":"m"}},`, MaxResults+2) + `{"message":{"text":"m"}}]}]}`
	tools, err := ParseSARIF(strings.NewReader(many), "")
	if err != nil || len(tools[0].Results) != MaxResults || tools[0].Omitted != 3 {
		t.Fatalf("tope de resultados: %v", err)
	}
}

func TestCobertura(t *testing.T) {
	gocov := "mode: set\nm/a/x.go:1.1,3.2 2 1\nm/a/x.go:3.2,6.2 1 0\nm/../fuera.go:1.1,2.2 1 1\n"
	c, err := ParseCoverage(strings.NewReader(gocov), FormatGo, "m/")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files) != 1 || c.Omitted != 1 || c.Total != 6 || c.Covered != 3 {
		t.Fatalf("%+v", c)
	}
	f := c.Files[0]
	if f.Path != "a/x.go" || !slices.Equal(f.Hit, []int32{1, 3}) || !slices.Equal(f.Miss, []int32{4, 6}) {
		t.Errorf("%+v", f)
	}

	lcov := "TN:\nSF:/w/repo/b.js\nDA:1,3\nDA:2,0\nDA:3,0\nend_of_record\n"
	c, err = ParseCoverage(strings.NewReader(lcov), FormatLCOV, "/w/repo")
	if err != nil || len(c.Files) != 1 || c.Files[0].Path != "b.js" || !slices.Equal(c.Files[0].Miss, []int32{2, 3}) {
		t.Fatalf("%v %+v", err, c)
	}

	var fe *FormatError
	if _, err := ParseCoverage(strings.NewReader("hola"), FormatGo, ""); !errors.As(err, &fe) {
		t.Errorf("sin mode: %v", err)
	}
	if _, err := ParseCoverage(strings.NewReader("SF:"+strings.Repeat("a", 70_000)), FormatLCOV, ""); !errors.Is(err, ErrTooBig) {
		t.Errorf("línea enorme: %v", err)
	}
	if GoModule([]byte("// x\nmodule \"example.com/m\"\n\ngo 1.22\n")) != "example.com/m" {
		t.Error("módulo")
	}
}

// Al pasar los topes se borran los viejos que no son vigentes; lo vigente y lo recién guardado no se tocan.
func TestQueSeBorraAlLlenarse(t *testing.T) {
	var all []Report // del más nuevo al más viejo
	for range MaxReports + 3 {
		all = append(all, Report{ID: uuid.New(), Kind: KindSARIF})
	}
	all[len(all)-1].Current = true
	added := map[uuid.UUID]bool{all[len(all)-2].ID: true}
	got := excess(all, added)
	want := []uuid.UUID{all[len(all)-3].ID, all[len(all)-4].ID, all[len(all)-5].ID}
	if !slices.Equal(got, want) {
		t.Fatalf("%v, se esperaba %v", got, want)
	}
}
