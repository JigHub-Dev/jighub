package jobs

import (
	"testing"

	"github.com/google/uuid"
)

func TestRitmoPorDestino(t *testing.T) {
	turns := newTurns()
	for i := range 3 {
		release, wait := turns.takeFor(uuid.New(), uuid.New(), uuid.New(), false, "victima.example", 2)
		if i < 2 {
			if release == nil {
				t.Fatalf("entrega %d: aplazada %v", i, wait)
			}
			release()
		} else if release != nil || wait <= 0 {
			t.Fatal("la tercera del minuto al mismo destino espera, aunque sea de otro dueño")
		}
	}
	if release, _ := turns.takeFor(uuid.New(), uuid.New(), uuid.New(), false, "otro.example", 2); release == nil {
		t.Fatal("otro destino no espera")
	}
}

func TestLosLentosNoOcupanTodosLosPuestos(t *testing.T) {
	turns := newTurns()
	owners := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	for _, o := range owners {
		turns.slowOwners[o] = &pace{took: 2 * webhookSlow, running: 1}
	}
	taken := 0
	for i := range webhookWorkers {
		if release, _ := turns.takeFor(owners[i%3], uuid.New(), uuid.New(), false, uuid.NewString(), 0); release != nil {
			taken++
		}
	}
	if taken != webhookSlowMax {
		t.Fatalf("los lentos tomaron %d puestos", taken)
	}
	if release, _ := turns.takeFor(uuid.New(), uuid.New(), uuid.New(), false, "rapido.example", 0); release == nil {
		t.Fatal("quien contesta enseguida tiene sitio")
	}
}
