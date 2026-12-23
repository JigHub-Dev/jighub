package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/store"
)

// La ficha enseña los cambios revertidos junto a los intentos; el motivo, que escribió otro, se pinta solo como texto.
func TestQueueRevertedInTheIssuePanel(t *testing.T) {
	var vm IssueVM
	vm.Proj = &ProjectRef{Org: store.Organization{Slug: "e"}, Project: store.Project{Slug: "p"}}
	vm.Queue.Reverted = []issues.RevertedTry{{Tx: 3, RevertTx: 4, Agent: "robot", Motive: "<script>x</script>", Why: "rompe la salida"}}
	vm.Queue.RevertedTotal = 2
	var b strings.Builder
	if err := queueReverted(vm).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{"/e/p/cambio/3", "/e/p/cambio/4", "&lt;script&gt;", "rompe la salida", "Hay 1 más antiguos"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if strings.Contains(got, "<script>") {
		t.Errorf("el motivo se pintó como HTML:\n%s", got)
	}
}
