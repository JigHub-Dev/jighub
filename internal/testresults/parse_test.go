package testresults

import (
	"errors"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	got, err := Parse(strings.NewReader(`<testsuites><testsuite name="api">
  <testcase classname="api.T" name="pasa" time="1.5"><system-out>ruido</system-out></testcase>
  <testcase classname="api.T" name="falla" file="/runner/w/a/b_test.go" line="7"><failure message="mal">traza</failure></testcase>
  <testcase name="revienta"><error>en internal/x/y.go:42: pánico</error></testcase>
  <testcase name="salta"><skipped/></testcase>
  <testcase name="a ratos" time="0.2"><flakyFailure message="una vez"/></testcase>
</testsuite></testsuites>`), "/runner/w")
	if err != nil {
		t.Fatal(err)
	}
	if got.Tests != 5 || got.Failed != 2 || got.Skipped != 1 || got.Millis != 1700 || got.Omitted != 0 || len(got.Cases) != 5 {
		t.Fatalf("%+v", got)
	}
	byName := map[string]Case{}
	for i, c := range got.Cases {
		if c.N != i {
			t.Errorf("orden %d %d", i, c.N)
		}
		byName[c.Name] = c
	}
	if c := byName["falla"]; c.Path != "a/b_test.go" || c.Line != 7 || c.Message != "mal" || StatusName(c.Status) != "failed" {
		t.Errorf("%+v", c)
	}
	if c := byName["revienta"]; c.Path != "internal/x/y.go" || c.Line != 42 || StatusName(c.Status) != "error" || c.Message == "" {
		t.Errorf("%+v", c)
	}
	if c := byName["a ratos"]; StatusName(c.Status) != "flaky" {
		t.Errorf("%+v", c)
	}
	if c := byName["pasa"]; c.Millis != 1500 || c.Detail != "" {
		t.Errorf("%+v", c)
	}
}

func TestWhere(t *testing.T) {
	for _, c := range []struct {
		file, text, strip, path string
		line                    int
	}{
		{"../fuera.go", "", "", "", 0},
		{"/etc/passwd", "", "", "", 0},
		{"", "solo_nombre.go:3", "", "", 0},
		{"", "at ../../x/y.js:3", "", "", 0},
		{"", "at src/y.js:3:9", "", "src/y.js", 3},
		{"", "/w/r/src/y.py:12: AssertionError", "/w/r", "src/y.py", 12},
	} {
		if p, l := Where(c.file, 0, c.text, c.strip); p != c.path || l != c.line {
			t.Errorf("%+v: %q %d", c, p, l)
		}
	}
}

func TestParseTopesYRechazos(t *testing.T) {
	many := "<testsuite>" + strings.Repeat(`<testcase name="x"/>`, MaxCases+2) + `<testcase name="mala"><failure/></testcase></testsuite>`
	got, err := Parse(strings.NewReader(many), "")
	if err != nil || len(got.Cases) != MaxCases || got.Omitted != 3 || got.Cases[0].Name != "mala" {
		t.Fatalf("%v %d %d", err, len(got.Cases), got.Omitted)
	}
	for _, doc := range []string{"", "<html/>", "<testsuite></testsuite>",
		`<!DOCTYPE x [<!ENTITY a SYSTEM "file:///etc/passwd">]><testsuite><testcase name="&a;"/></testsuite>`,
		"<testsuite>" + strings.Repeat("<testsuite>", 100) + strings.Repeat("</testsuite>", 101)} {
		if _, err := Parse(strings.NewReader(doc), ""); !errors.Is(err, ErrFormat) {
			t.Errorf("%.60q: %v", doc, err)
		}
	}
}
