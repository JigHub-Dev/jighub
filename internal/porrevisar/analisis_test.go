package porrevisar

import (
	"testing"

	"github.com/google/uuid"
)

// La señal solo llega a las filas de código de los proyectos donde se ven los resultados, y no cambia el orden.
func TestSenalDeAnalisis(t *testing.T) {
	seen, hidden := uuid.New(), uuid.New()
	items := []Item{
		{Kind: KindAsked, Project: seen, Number: 3},
		{Kind: KindChange, Project: seen, Tx: 7},
		{Kind: KindAsked, Project: hidden, Number: 3},
		{Kind: KindApproval, Project: seen, Approval: "A1"},
	}
	attachSignals(items, map[uuid.UUID]bool{seen: true}, map[signalKey][2]int{
		{project: seen, number: 3}:   {2, 1},
		{project: seen, tx: 7}:       {1, 0},
		{project: hidden, number: 3}: {9, 9},
		{project: seen}:              {5, 5},
	})
	for i, want := range []string{"análisis: 2 resultados (1 grave)", "análisis: 1 resultado nuevo", "", ""} {
		if got := items[i].Signal(); got != want {
			t.Errorf("fila %d: %q, se esperaba %q", i, got, want)
		}
	}
}
