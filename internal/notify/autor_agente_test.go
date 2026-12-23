package notify_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Lo revertido y lo que hay que reparar le llega también al agente que lo entró, no solo a quien responde por él.
func TestLaReversionLlegaAlAgenteAutor(t *testing.T) {
	u := ids(2) // 0 quien responde, 1 la cuenta del agente
	who := notify.Who{Responsible: u[:1], Author: u[1:]}
	p := store.Project{ID: uuid.New()}
	for _, k := range []notify.Kind{notify.KindRevert, notify.KindRepair} {
		if d := notify.Plan(notify.Event{Project: p, Kind: k, Actor: "a"}, who); len(d) != 2 || d[1].User != u[1] {
			t.Fatalf("%s: %+v", k, d)
		}
	}
	// Con aviso de reparación, el de la reversión sobra.
	if d := notify.Plan(notify.Event{Project: p, Kind: notify.KindRevert, Data: map[string]any{"repair": true}}, who); len(d) != 0 {
		t.Fatalf("reversión con reparación: %+v", d)
	}
}
