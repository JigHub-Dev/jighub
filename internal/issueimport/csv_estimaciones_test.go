package issueimport

import "testing"

func TestCSVEstimacion(t *testing.T) {
	f := mustCSV(t, "Summary,Custom field (Story Points)\nA,3.0\nB,M\nC,mucho\nD,\n")
	m := f.Propose()
	if len(m.Estimates) != 1 || m.Estimates[0] != 1 {
		t.Fatalf("columnas = %+v", m)
	}
	p, err := f.Preview(m, csvNow())
	if err != nil || p.Ready != 4 || len(p.Sample) < 3 {
		t.Fatalf("vista previa = %+v %v", p, err)
	}
	if p.Sample[0].Estimate != "3" || p.Sample[1].Estimate != "3" || p.Sample[2].Estimate != "" {
		t.Fatalf("estimaciones = %+v", p.Sample)
	}
	// El valor cero del emparejado no lee ninguna columna.
	p, err = f.Preview(CSVMapping{Title: 0, Body: -1, Status: -1, Milestone: -1, Date: -1, Author: -1, ID: -1, Type: -1}, csvNow())
	if err != nil || p.Sample[0].Estimate != "" {
		t.Fatalf("sin columna = %+v %v", p, err)
	}
}
