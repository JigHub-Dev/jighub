package histlineas

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/tapado"
)

// Varias peticiones de la misma versión calculan una vez, y si el que calculaba falla, quien esperaba hace el suyo.
func TestLoSeguidoSeCalculaUnaVezYElFalloNoSeHereda(t *testing.T) {
	c := NewResults(1 << 20)
	var loads atomic.Int32
	started, finish := make(chan struct{}), make(chan struct{})
	load := func(err error) func() (MoveResult, error) {
		return func() (MoveResult, error) {
			if loads.Add(1) == 1 {
				close(started)
				<-finish
				return MoveResult{}, err
			}
			return MoveResult{LineTx: []uint64{7}}, nil
		}
	}
	var wg sync.WaitGroup
	var first error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, first = c.get(context.Background(), "v", load(context.Canceled))
	}()
	<-started
	waiting := make([]error, 5)
	for i := range waiting {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, waiting[i] = c.get(context.Background(), "v", load(nil))
		}()
	}
	time.Sleep(100 * time.Millisecond) // que lleguen a esperar
	close(finish)
	wg.Wait()
	if !errors.Is(first, context.Canceled) {
		t.Errorf("quien calculaba recibe su error: %v", first)
	}
	for _, err := range waiting {
		if err != nil {
			t.Errorf("quien esperaba heredó el error: %v", err)
		}
	}
	if n := loads.Load(); n != 2 {
		t.Errorf("se calculó %d veces; la que falló y una más", n)
	}
}

// Lo guardado va sin tapar: cada petición tapa su copia.
func TestLoGuardadoSeTapaEnCadaPeticion(t *testing.T) {
	const clave = "AKIA" + "Q7RXM2PL9KD4WZTN"
	if !tapado.Puesto() {
		tapado.Registrar(func(s string) string { return strings.ReplaceAll(s, clave, "[clave tapada: x]") })
		t.Cleanup(func() { tapado.Registrar(func(s string) string { return s }) })
	}
	jd := jigd.New("no-existe")
	outsider := false
	jd.SetTapado(func(context.Context, string) bool { return outsider })
	stored := MoveResult{Info: map[uint64]jigd.BlameRange{3: {Motive: "usa " + clave, Task: "rotar " + clave}}}
	read := func() jigd.BlameRange { return forReader(context.Background(), jd, "p", stored).Info[3] }
	if r := read(); r.Motive != "usa "+clave {
		t.Errorf("un miembro ve el original: %q", r.Motive)
	}
	outsider = true
	if r := read(); strings.Contains(r.Motive+r.Task, clave) {
		t.Errorf("quien no es miembro: %q %q", r.Motive, r.Task)
	}
	if stored.Info[3].Motive != "usa "+clave {
		t.Errorf("tapar cambió lo guardado: %q", stored.Info[3].Motive)
	}
}
