package junit

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	r, ok := Parse([]byte(`<?xml version="1.0"?>
<testsuites><testsuite name="api">
  <testcase classname="api.Test" name="pasa"/>
  <testcase name="falla"><failure message="quería 1">traza <![CDATA[<b>]]></failure></testcase>
  <testcase name="revienta"><error message="pánico"/></testcase>
  <testcase name="salta"><skipped/></testcase>
</testsuite></testsuites>`))
	if !ok || r.Tests != 4 || r.Passed() != 1 || r.Failed != 1 || r.Errored != 1 || r.Skipped != 1 || len(r.Bad) != 2 {
		t.Fatalf("%v %+v", ok, r)
	}
	if c := r.Bad[0]; c.Suite != "api" || c.Name != "falla" || c.Message != "quería 1" || c.Detail != "traza <b>" || c.Error {
		t.Errorf("%+v", c)
	}
	if !r.Bad[1].Error {
		t.Error("el segundo es un error")
	}
}

func TestParseTopesYRechazos(t *testing.T) {
	many := "<testsuite>" + strings.Repeat(`<testcase name="x"><failure/></testcase>`, maxCases+3) + "</testsuite>"
	if r, ok := Parse([]byte(many)); !ok || !r.Cut || len(r.Bad) != maxCases || r.Failed != maxCases+3 {
		t.Errorf("%v %d %d", ok, len(r.Bad), r.Failed)
	}
	for _, s := range []string{"", "hola", "<html/>", "<testsuite></testsuite>", "<testsuite><testcase>", `<!DOCTYPE x [<!ENTITY a "b">]><testsuite><testcase name="&a;"/></testsuite>`} {
		if _, ok := Parse([]byte(s)); ok {
			t.Errorf("%q no es un informe", s)
		}
	}
}
