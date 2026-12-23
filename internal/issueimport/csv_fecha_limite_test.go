package issueimport

import "testing"

func TestCSVFechaLimite(t *testing.T) {
	// «vence» es la columna de la descarga de jighub; «Due date», la de Jira y Linear. Puede estar lejos en el futuro.
	for _, head := range []string{"vence", "Due date", "Due Date"} {
		f := mustCSV(t, "Summary,"+head+"\nA,2031-03-04\nB,31/12/2020\nC,pronto\nD,\n")
		m := f.Propose()
		if len(m.Dues) != 1 || m.Dues[0] != 1 {
			t.Fatalf("%s: columnas = %+v", head, m)
		}
		p, err := f.Preview(m, csvNow())
		if err != nil || p.Ready != 4 || len(p.Sample) < 4 {
			t.Fatalf("%s: vista previa = %+v %v", head, p, err)
		}
		if p.Sample[0].Due != "2031-03-04" || p.Sample[1].Due != "2020-12-31" || p.Sample[2].Due != "" || p.Sample[3].Due != "" || p.NotesTotal != 1 {
			t.Fatalf("%s: fechas = %+v, %d notas", head, p.Sample, p.NotesTotal)
		}
	}
}
