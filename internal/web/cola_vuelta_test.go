package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// La ficha enseña los cambios revertidos junto a los intentos; el motivo, que escribió otro, se pinta solo como texto.
func TestQueueRevertedInTheIssuePanel(t *testing.T) {
	var vm vbase.IssueVM
	vm.Proj = &vbase.ProjectRef{Org: store.Organization{Slug: "e"}, Project: store.Project{Slug: "p"}}
	vm.Queue.Reverted = []issues.RevertedTry{{Tx: 3, RevertTx: 4, Agent: "robot", Motive: "<script>x</script>", Why: "rompe la salida"}}
	vm.Queue.RevertedTotal = 2
	var b strings.Builder
	if err := vrevision.QueueReverted(vm).Render(context.Background(), &b); err != nil {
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

// La ficha de un issue libre en la cola dice por qué no se reparte y por qué no se lo lleva nadie.
func TestQueueWhyInTheIssuePanel(t *testing.T) {
	var vm vbase.IssueVM
	vm.Proj = &vbase.ProjectRef{Org: store.Organization{Slug: "e"}, Project: store.Project{Slug: "p"}}
	vm.Issue.State = "open"
	vm.Queue.In, vm.Queue.MaxTries = true, 3
	vm.Queue.Waiting = "bloqueado por otro issue abierto"
	vm.Queue.Why = []string{"Además: espera una respuesta <b>."}
	var b strings.Builder
	if err := vrevision.IssueQueuePanel(vm).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"En espera: bloqueado por otro issue abierto.", "Además: espera una respuesta &lt;b&gt;."} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("falta %q en:\n%s", want, b.String())
		}
	}
}
