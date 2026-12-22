//go:build unix

package pintor

import (
	"os"
	"testing"
	"time"

	"jighub/internal/tope"
)

// Con un solo pintor una pintada no lo ocupa más de 1 s de procesador; con dos, cada una tiene 2 s. El vigilante es el
// mismo para toda operación, así que vale para lo que pase por él.
func TestProcesadorDeUnaPintada(t *testing.T) {
	for _, c := range []struct {
		limit int64
		want  time.Duration
	}{{tope.MinLimit, time.Second}, {896 << 20, 2 * time.Second}} {
		p := StartFor(c.limit, os.Args[0])
		w := <-p.slots
		opts, err := encode("")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.roundtrip(request{Op: "prueba.cpu", Opts: opts, CPU: p.cpu}, 30*time.Second); err == nil {
			t.Fatal("la pintada sin fin contestó")
		}
		own, _ := w.kill()
		spent := w.cmd.ProcessState.UserTime() + w.cmd.ProcessState.SystemTime()
		p.slots <- nil
		if cap(p.slots) == 2 {
			if other := <-p.slots; other != nil {
				other.kill()
			}
		}
		t.Logf("límite %d MiB: %d pintores, tope %v, gastado %v", c.limit>>20, cap(p.slots), p.cpu, spent)
		if p.cpu != c.want || !own || spent < c.want || spent > c.want+500*time.Millisecond {
			t.Errorf("límite %d MiB: tope %v (se esperaba %v), muerte propia %v, gastado %v", c.limit>>20, p.cpu, c.want, own, spent)
		}
	}
}
