package revisarconfig

import "testing"

func TestMatchSegmentsComoJig(t *testing.T) {
	paths := []string{"a/b/x.go", "Cargo.toml", "backend/internal/money/y.go"}
	for pattern, want := range map[string]bool{
		"backend/internal/money/**": true, "**/x.go": true, "**/Cargo.toml": true, "Cargo.toml": true, "a/*/x.go": true,
		"a/b/x.??": true, "x.go": false, "a/*.go": false, "cargo.toml": false, "backend/money/**": false, "a/**/x.go": true,
	} {
		if matchesAny(pattern, paths) != want {
			t.Errorf("%q: %v", pattern, !want)
		}
	}
}

func TestCheckZone(t *testing.T) {
	r := ConfigReport{}
	r.CheckZone("dinero", []string{"pagos/**", "*.sql", "a.go"}, []string{"a.go", "db/x.sql"})
	if len(r.Problems) != 2 || len(r.Checked) != 1 {
		t.Fatalf("%+v", r)
	}
}
