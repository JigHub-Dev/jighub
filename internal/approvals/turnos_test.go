package approvals

import (
	"strconv"
	"sync"
	"testing"
)

// El número de la aprobación viene de la petición: pedir muchos distintos no puede crear candados nuevos.
func TestInventarAprobacionesNoCreaCandados(t *testing.T) {
	seen := map[*sync.Mutex]bool{}
	for i := range 100_000 {
		seen[turnFor("app//A"+strconv.Itoa(i))] = true
	}
	if len(seen) > len(deciding) {
		t.Fatalf("%d candados para aprobaciones inventadas; el tope es %d", len(seen), len(deciding))
	}
	if turnFor("app//A7") != turnFor("app//A7") {
		t.Fatal("la misma aprobación tiene que hacer fila en el mismo candado")
	}
}
