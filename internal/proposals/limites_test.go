package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

func TestLosTopesSoloSeSubenYNoPasanDelMaximoNiDeLaMemoria(t *testing.T) {
	const sobrada = 1 << 30
	t.Cleanup(func() { proposals.SetLimits(proposals.Limits{}, sobrada) })
	factory := proposals.Limits{Files: proposals.MaxFiles, FileBytes: proposals.MaxFileBytes, Total: proposals.MaxTotal}
	for name, c := range map[string]struct {
		asked proposals.Limits
		pool  int64
		want  proposals.Limits
	}{
		"sin pedir nada": {proposals.Limits{}, sobrada, factory},
		"no se bajan":    {proposals.Limits{Files: 1, FileBytes: 1, Total: 1}, sobrada, factory},
		"subidos":        {proposals.Limits{Files: 500, FileBytes: 4 << 20, Total: 24 << 20}, sobrada, proposals.Limits{Files: 500, FileBytes: 4 << 20, Total: 24 << 20}},
		"máximo duro":    {proposals.Limits{Files: 1 << 20, FileBytes: 1 << 30, Total: 1 << 30}, sobrada, proposals.Limits{Files: proposals.HardMaxFiles, FileBytes: proposals.HardMaxFileBytes, Total: proposals.HardMaxTotal}},
		"la memoria":     {proposals.Limits{Total: 32 << 20}, 132 << 20, proposals.Limits{Files: proposals.MaxFiles, FileBytes: proposals.MaxFileBytes, Total: 10 << 20}},
		"poca memoria":   {proposals.Limits{Total: 32 << 20}, 64 << 20, factory},
	} {
		if got := proposals.SetLimits(c.asked, c.pool); got != c.want || proposals.CurrentLimits() != c.want {
			t.Errorf("%s: %+v, se esperaba %+v", name, got, c.want)
		}
	}
}
