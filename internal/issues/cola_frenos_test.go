package issues_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/issues"
)

// De lo que frena a una tarea para todos salen todos los motivos; Waiting es el primero.
func TestQueueItemStopsListsEveryReason(t *testing.T) {
	i := issues.QueueItem{Changed: true, Blocked: true, Tries: 3, MaxTries: 3, Unmatched: "ninguno puede"}
	want := []string{"cambió su texto: una persona que gestiona issues tiene que releerlo y volver a ponerlo, en su ficha o con «jh cola poner»", "3 intentos sin éxito: espera a una persona", "bloqueado por otro issue abierto"}
	if got := i.Stops(); !slices.Equal(got, want) || i.Waiting() != want[0] {
		t.Fatalf("frenos: %q; waiting %q", strings.Join(got, " | "), i.Waiting())
	}
	free := issues.QueueItem{MaxTries: 3, Unmatched: "ninguno puede"}
	if got := free.Stops(); len(got) != 0 || free.Waiting() != free.Unmatched {
		t.Fatalf("sin frenos: %q; waiting %q", got, free.Waiting())
	}
	i.Holder = "bot"
	if len(i.Stops()) != 0 || i.Waiting() != "" {
		t.Fatalf("tomado: %q", i.Stops())
	}
}
