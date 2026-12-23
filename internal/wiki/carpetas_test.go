package wiki

import "testing"

func TestCarpetasPorElTitulo(t *testing.T) {
	groups := ByFolder([]Item{{Title: "CI/CD"}, {Title: "guias / Instalar"}, {Title: "Inicio"}, {Title: "guias / red / DNS"}})
	var got []string
	for _, g := range groups {
		for _, p := range g.Pages {
			got = append(got, g.Folder+"|"+PageName(p.Title))
		}
	}
	want := []string{"|CI/CD", "|Inicio", "guias|Instalar", "guias / red|DNS"}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %q, quería %q", i, got[i], want[i])
		}
	}
	if !UnderFolder("guias / red / DNS", "Guias") || UnderFolder("guiasx / a", "guias") || UnderFolder("guias", "guias") {
		t.Error("UnderFolder")
	}
}
