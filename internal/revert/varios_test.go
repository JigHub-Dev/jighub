package revert_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/revert"
)

func TestParseSelection(t *testing.T) {
	for in, want := range map[string][]uint64{
		"12":                     {12},
		"@12 @15, 20..@22":       {22, 21, 20, 15, 12},
		"15-13":                  {15, 14, 13},
		"@3 @3 2..3":             {3, 2},
		"@1..@20":                {20, 19, 18, 17, 16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1},
		"  @4;\n@5  ":            {5, 4},
		strings.Repeat("7 ", 30): {7},
	} {
		got, err := revert.ParseSelection(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %v %v (se esperaba %v)", in, got, err, want)
		}
	}
	for _, in := range []string{"", "  ", "x", "@0", "12 - 15", "..4", "@1..@21", "1..11 21..31", "18446744073709551615..1"} {
		if got, err := revert.ParseSelection(in); err == nil {
			t.Errorf("%q debía rechazarse y dio %v", in, got)
		}
	}
	if got := revert.FormatSelection([]uint64{15, 4, 9}); got != "@4 @9 @15" {
		t.Errorf("formato: %q", got)
	}
}

func TestBlocker(t *testing.T) {
	for name, c := range map[string]struct {
		steps []revert.Step
		want  string
	}{
		"limpio":         {[]revert.Step{{Tx: 3, State: revert.StepRevert}}, ""},
		"uno ya hecho":   {[]revert.Step{{Tx: 3, State: revert.StepRevert}, {Tx: 2, State: revert.StepAlready}}, ""},
		"nada que hacer": {[]revert.Step{{Tx: 2, State: revert.StepAlready}}, "No queda nada"},
		"esperando":      {[]revert.Step{{Tx: 4, State: revert.StepPending}, {Tx: 2, State: revert.StepRevert, Waits: 4}}, "apruebe"},
		"rechazado":      {[]revert.Step{{Tx: 1, State: revert.StepRefused}}, "@1 no se puede"},
	} {
		got := revert.Batch{Steps: c.steps}.Blocker()
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
