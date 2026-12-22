package analysis

import (
	"strings"
	"testing"

	"jighub/internal/checks"
)

func TestJuicioDeLosUmbrales(t *testing.T) {
	for _, c := range []struct {
		failing int64
		partial bool
		want    string
	}{{0, false, checks.Success}, {1, false, checks.Failure}, {3, true, checks.Failure}, {0, true, checks.Error}} {
		if got := judgeResults(c.failing, c.partial); got.state != c.want || got.name != CheckResults {
			t.Errorf("resultados %d, parcial %v: %+v", c.failing, c.partial, got)
		}
	}
	for _, c := range []struct {
		minimum        int
		covered, total int64
		want           string
	}{{80, 80, 100, checks.Success}, {80, 799, 1000, checks.Failure}, {100, 1, 1, checks.Success}, {1, 0, 0, checks.Error}} {
		if got := judgeCoverage(c.minimum, c.covered, c.total); got.state != c.want || got.name != CheckCoverage {
			t.Errorf("cobertura %d%% con %d de %d: %+v", c.minimum, c.covered, c.total, got)
		}
	}
}

func TestNombreDeHerramientaNeutralizado(t *testing.T) {
	for in, want := range map[string]string{
		"CodeQL":                  "CodeQL",
		"Trivy 0.58":              "Trivy 0.58",
		"evil.example.com":        "evil example com",
		"<!channel> @everyone":    "channel everyone",
		"[ver](https://x.y/z)":    "ver https x y z",
		"*_`":                     "_",
		"<>[]()":                  "herramienta sin nombre",
		strings.Repeat("a", 90):   strings.Repeat("a", maxToolName),
		"línea\nsegunda\u202elin": "línea segunda lin",
	} {
		if got := neutralName(in); got != want {
			t.Errorf("neutralName(%q) = %q, quería %q", in, got, want)
		}
	}
}

func TestQueEsGrave(t *testing.T) {
	for _, c := range []struct {
		r    Result
		want bool
	}{
		{Result{Security: true, Rank: 0}, true},
		{Result{Security: true, Rank: 1}, true},
		{Result{Security: true, Rank: 2}, false},
		{Result{Security: false, Rank: 0}, false},
	} {
		if graveResult(c.r) != c.want {
			t.Errorf("%+v", c.r)
		}
	}
}
