package analysis

import "testing"

func TestCoberturaDeLaInsignia(t *testing.T) {
	covered, total := currentCoverage([]Report{
		{Kind: KindCoverage, Current: true, LinesCovered: 8, LinesTotal: 10},
		{Kind: KindCoverage, Current: true, LinesCovered: 1, LinesTotal: 10},
		{Kind: KindCoverage, LinesCovered: 10, LinesTotal: 10}, // ya no es el vigente
		{Kind: KindSARIF, Current: true},
	})
	if covered != 9 || total != 20 {
		t.Errorf("suma de los vigentes: %d de %d", covered, total)
	}
	for badge, want := range map[string]bool{BadgeCoverage: true, BadgeGreen: true, BadgeProposals: true, "version": false, "": false} {
		if knownBadge(badge) != want {
			t.Errorf("%q: %v", badge, !want)
		}
	}
}
