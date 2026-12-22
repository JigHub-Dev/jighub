package boards_test

import (
	"testing"
	"time"

	"jighub/internal/boards"
)

// Lo guardado antes de los tipos de la organización dice `tipo` y se refiere a la clase: la columna de las vistas y los
// filtros `tipo:idea` siguen igual, sin convertir nada. El tipo de la organización va en `tipo_issue`.
func TestLoGuardadoConTipoSigueSiendoLaClase(t *testing.T) {
	if boards.ColKind != "tipo" || boards.ColType != "tipo_issue" {
		t.Fatalf("claves de columna: clase %q, tipo %q", boards.ColKind, boards.ColType)
	}
	d := &boards.Data{}
	idea := boards.Item{Number: 1, State: "open", Kind: "idea", Type: "Error"}
	other := boards.Item{Number: 2, State: "open", Kind: "issue"}

	for _, c := range []struct {
		key, first string
	}{{"tipo", "idea"}, {"tipo_issue", "Error"}} {
		groups := d.GroupBy([]boards.Item{idea, other}, c.key)
		found := false
		for _, g := range groups {
			if g.Title == c.first && len(g.Items) == 1 && g.Items[0].Number == 1 {
				found = true
			}
		}
		if !found {
			t.Errorf("agrupar por %s: %+v", c.key, groups)
		}
	}

	today := time.Now()
	for _, q := range []string{"tipo:idea", "tipo:IDEA", "type:idea"} {
		f := boards.ParseFilter(q, nil)
		if !f.Match(d, idea, today) || f.Match(d, other, today) || f.Query.TypeName != "" {
			t.Errorf("%s no filtra por clase: %+v", q, f.Query)
		}
	}
	if f := boards.ParseFilter("tipo:error", nil); !f.Match(d, idea, today) || f.Match(d, other, today) {
		t.Error("tipo:error no filtra por el tipo de la organización")
	}
}
