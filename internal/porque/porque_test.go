package porque

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/issues"
)

// Del agente propio se dice nombre y detalle; de los ajenos, solo cuántos y por qué.
func TestItemLinesHidesOtherPeoplesAgents(t *testing.T) {
	item := issues.QueueItem{Number: 1, MaxTries: 3, Level: 3}
	askers := []asker{
		{taker: issues.Taker{Agent: "mio", Level: 1}, mine: true},
		{taker: issues.Taker{Agent: "secreto-uno", Level: 1}},
		{taker: issues.Taker{Agent: "secreto-dos", Level: 2}},
		{taker: issues.Taker{Agent: "secreto-tres", Level: 3}, gates: []reason{{"detalle que no sale", "en pausa"}}},
		{taker: issues.Taker{Agent: "libre", Level: 3}, mine: true},
	}
	got := itemLines(item, askers, false)
	want := []string{
		"@mio: el nivel que pide es mayor que el declarado.",
		"@libre: " + couldTake + ".",
		"2 agentes de otras personas: el nivel que pide es mayor que el declarado.",
		"Un agente de otra persona: en pausa.",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("motivos:\n%s", strings.Join(got, "\n"))
	}
	// Con algo que la frena para todos, de quien encaja no se dice que pueda tomarla.
	item.Blocked = true
	if got := itemLines(item, askers[4:], false); len(got) != 0 {
		t.Fatalf("bloqueada: %v", got)
	}
}
