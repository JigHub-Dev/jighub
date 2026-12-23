package junit

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	f.Add(`<testsuites><testsuite name="s"><testcase name="a"><failure message="m">x</failure></testcase></testsuite></testsuites>`)
	f.Add(`<testsuite><testcase><failure><testcase/></failure></testcase></testsuite>`)
	f.Add(`<testsuite><failure/><skipped/></testsuite></testcase>`)
	f.Add("<testsuite>" + strings.Repeat("<testsuite>", 1000))
	f.Fuzz(func(t *testing.T, doc string) {
		r, ok := Parse([]byte(doc))
		if ok && (len(r.Bad) > maxCases || r.Passed() < 0 || r.Tests < len(r.Bad)) {
			t.Fatalf("resumen imposible: %+v", r)
		}
	})
}
