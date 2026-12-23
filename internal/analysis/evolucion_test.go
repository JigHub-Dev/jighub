package analysis

import "testing"

func TestEvolucion(t *testing.T) {
	got := Trends([]Report{
		{Kind: KindCoverage, Tool: "go", Tx: 3, LinesCovered: 1, LinesTotal: 2},
		{Kind: KindCoverage, Tool: "go", Tx: 9, LinesCovered: 3, LinesTotal: 4},
		{Kind: KindSARIF, Tool: "vet", Tx: 9, Results: 5},
		{Kind: KindSARIF, Tool: "vet", Tx: 4, Results: 2},
		{Kind: KindSARIF, Tool: "vet", Tx: 1, Results: 2},
		{Kind: KindSARIF, Tool: "solo", Tx: 1},
	}, 2)
	if len(got) != 2 || got[0].Tool != "go" || got[1].Tool != "vet" {
		t.Fatalf("series: %+v", got)
	}
	if p := got[0].Points[0]; p.Tx != 9 || p.Value != "75,0 %" || p.Change != "+25,0 puntos" || p.Better != 1 {
		t.Errorf("cobertura: %+v", p)
	}
	if p := got[0].Points[1]; p.Change != "" {
		t.Errorf("el más antiguo: %+v", p)
	}
	vet := got[1].Points
	if len(vet) != 2 || vet[0].Change != "+3" || vet[0].Better != -1 || vet[1].Change != "igual" {
		t.Errorf("resultados: %+v", vet)
	}
}
