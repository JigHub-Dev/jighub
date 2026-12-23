package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/testresults"
)

// Lo que dice una prueba vino en el informe: sale escapado.
func TestPanelDePruebasEscapa(t *testing.T) {
	vm := &TestsVM{Counts: testresults.Counts{Tests: 1, Failed: 1}, More: 2, Rows: []testRow{{Result: testresults.Result{Case: testresults.Case{
		Name: "<img src=x>", Message: "<script>a()</script>", Detail: "</pre><b>", Path: "a/b.go", Line: 3}}, Href: "/o/p/archivo/a/b.go#L3"}}}
	var out strings.Builder
	if err := testsPanel(vm).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, bad := range []string{"<img", "<script>", "</pre><b>"} {
		if strings.Contains(got, bad) {
			t.Errorf("sin escapar: %s", bad)
		}
	}
	for _, want := range []string{"a/b.go:3", "1 prueba:", "1 fallan"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %s", want, got)
		}
	}
}

func TestSeccionDePruebasDelProyecto(t *testing.T) {
	vm := &ProjectTestsVM{Tx: 4, Unstable: []testresults.Flaky{{Name: "a<b", Contents: 2, LastTx: 4}},
		Slow: []testresults.Result{{Case: testresults.Case{Name: "lenta", Millis: 1500}}}}
	var out strings.Builder
	if err := projectTestsSection("/o/p", vm).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"a&lt;b", "1.5s", "/o/p/cambio/4"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %s", want, got)
		}
	}
}
