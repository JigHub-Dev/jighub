package api

import (
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/checks"
)

// El «no» a un check, a un umbral o a unos ajustes dice su campo.
func TestElNoDeUnCheckDiceElCampo(t *testing.T) {
	for _, c := range []struct {
		err   error
		campo string
	}{
		{checks.ErrState, "state"},
		{checks.ErrReserved, "name"},
		{analysis.ErrBatch, "ids"},
	} {
		if d, ok := fieldOf(c.err); !ok || d.Field != c.campo {
			t.Errorf("%v: %+v %v, quería %s", c.err, d, ok, c.campo)
		}
	}
	if d := thresholdField(analysis.Threshold{Kind: analysis.ThresholdCoverage}); d.Field != "min" {
		t.Errorf("umbral: %+v", d)
	}
	if d := settingsField(analysis.Settings{GateCoverage: 101}); d.Field != "gate_coverage" {
		t.Errorf("ajustes: %+v", d)
	}
}
