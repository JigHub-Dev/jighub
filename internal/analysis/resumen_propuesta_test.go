package analysis

import "testing"

func TestResumenDeUnaVersion(t *testing.T) {
	got := digest([]ProposalReport{
		{Kind: KindSARIF, Tool: "vet", Results: 3, Findings: []Result{{Rank: 3, Fingerprint: "nota"}, {Rank: 1, Fingerprint: "viejo"}, {Rank: 1, Fingerprint: "error"}}},
		{Kind: KindCoverage, Tool: "go", Measured: true, Added: map[string][]int32{"a.go": {1, 4}},
			Files: []FileCover{{Path: "a.go", Hit: []int32{1, 2}, Miss: []int32{3, 3}}}},
	}, map[[2]string]map[string]bool{{"vet", ""}: {"viejo": true}})
	if got.NNew != 2 || len(got.New) != 2 || got.New[0].Fingerprint != "error" || got.Tools[0].New != 2 {
		t.Errorf("nuevos: %+v", got)
	}
	if !got.HasCoverage || !got.Measured || got.Covered != 2 || got.Changed != 3 {
		t.Errorf("cobertura: %d de %d", got.Covered, got.Changed)
	}
}
