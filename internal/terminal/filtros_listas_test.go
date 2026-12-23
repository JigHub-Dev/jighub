package terminal

import (
	"slices"
	"testing"
)

func TestLosFiltrosDeListaSeEscribenComoLaBusqueda(t *testing.T) {
	p := &peticion{valores: map[string]string{"etiqueta": "bug, buen primer cambio", "autor": "@me", "hito": "v1 beta"}}
	got, err := p.calificadores([2]string{"etiqueta", "etiqueta"}, [2]string{"autor", "autor"}, [2]string{"hito", "hito"}, [2]string{"revisor", "revisor"})
	want := []string{"etiqueta:bug", `etiqueta:"buen primer cambio"`, "autor:@me", `hito:"v1 beta"`}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	for _, mal := range []string{"", `a"b`, "bug,"} {
		p.valores = map[string]string{"etiqueta": mal}
		if _, err := p.calificadores([2]string{"etiqueta", "etiqueta"}); err == nil {
			t.Errorf("%q tenía que fallar", mal)
		}
	}
}

func TestLaConsultaDeIssuesPoneElEstado(t *testing.T) {
	for _, c := range []struct{ estado, buscar, want string }{
		{"", "", "label:x is:open"},
		{"", "is:closed login", "is:closed login label:x"},
		{"closed", "", "label:x is:closed"},
		{"all", "", "label:x"},
		{"open", "is:closed", "is:closed label:x is:open"},
	} {
		got, err := consultaDeIssues(c.estado, c.buscar, []string{"label:x"})
		if err != nil || got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
	if _, err := consultaDeIssues("cerradas", "", nil); err == nil {
		t.Error("un estado que no existe no vale")
	}
}
