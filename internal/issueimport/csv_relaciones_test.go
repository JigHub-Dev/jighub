package issueimport

import (
	"slices"
	"testing"
)

func TestCSVRelacionesEntreFilas(t *testing.T) {
	f, err := ReadCSV("jira.csv", []byte("Issue key,Issue id,Summary,Parent id,Inward issue link (Blocks),Outward issue link (Blocks)\n"+
		"A-1,100,raíz,,,A-3\n"+
		"A-2,101,hijo,100,A-1,\n"+
		"A-3,102,otro,A-99,A-1,A-3\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := f.Propose()
	if !slices.Equal(m.Parents, []int{3}) || !slices.Equal(m.Blockers, []int{4}) || !slices.Equal(m.Blocks, []int{5}) {
		t.Fatalf("columnas: %v %v %v", m.Parents, m.Blockers, m.Blocks)
	}
	tab, err := f.table(m, csvNow())
	if err != nil {
		t.Fatal(err)
	}
	// Filas 2, 3 y 4. «A-1 bloquea A-3» viene dicho por las dos puntas y es una sola; A-3 no se bloquea a sí mismo.
	want := []csvLink{{from: 2, to: 4}, {parent: true, from: 3, to: 2}, {from: 2, to: 3}}
	if tab.links != len(want) {
		t.Fatalf("relaciones: %d", tab.links)
	}
	var got []csvLink
	for _, r := range tab.rows {
		for _, l := range r.links {
			if !slices.Contains(got, l) {
				got = append(got, l)
			}
		}
	}
	for _, l := range want {
		if !slices.Contains(got, l) {
			t.Errorf("falta %+v en %+v", l, got)
		}
	}
	// El padre que no está y la fila que se nombra a sí misma se dicen.
	if len(tab.rows[2].notes) != 2 {
		t.Errorf("avisos: %v", tab.rows[2].notes)
	}
}

func TestCSVRelacionesConIdentificadorRepetido(t *testing.T) {
	f, err := ReadCSV("h.csv", []byte("id,title,parent\n1,uno,\n1,otro distinto,\n2,hijo,1\n"))
	if err != nil {
		t.Fatal(err)
	}
	tab, err := f.table(f.Propose(), csvNow())
	if err != nil {
		t.Fatal(err)
	}
	if tab.links != 0 || len(tab.rows[2].notes) != 1 {
		t.Fatalf("un identificador repetido no vale: %d %v", tab.links, tab.rows[2].notes)
	}
}
