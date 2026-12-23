package md

import "testing"

// La API saca el índice pintando como la web: las anclas tienen que ser las de la página.
func TestApartadosDeUnaPaginaDeWiki(t *testing.T) {
	html, err := RenderRichWith([]byte("# Uno\n\ntexto\n\n## Dos\n\n# Tres\n"), nil, RichOptions{Wiki: &WikiLinks{}})
	if err != nil {
		t.Fatal(err)
	}
	got := PageSections(html)
	want := []PageSection{{ID: idPrefix + "uno", Text: "Uno"}, {ID: idPrefix + "dos", Text: "Dos", Sub: true}, {ID: idPrefix + "tres", Text: "Tres"}}
	if len(got) != len(want) {
		t.Fatalf("apartados: %+v en %s", got, html)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("apartado %d: %+v", i, got[i])
		}
	}
}
