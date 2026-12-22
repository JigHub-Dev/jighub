package pintor

import (
	"bytes"
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

func init() {
	// Dibujar gasta más procesador que el de una visita sin sesión y menos que el de una con cuenta.
	Register("prueba.formula-cara", func(src []byte, _ string) (string, error) {
		if MathOff() {
			return "sin dibujar " + string(src), nil
		}
		for from := cpuTime(); cpuTime()-from < anonCPU+anonCPU/4; {
		}
		return "dibujado " + string(src), nil
	})
	Formulas("prueba.formula-cara", func(src []byte) bool { return bytes.IndexByte(src, '$') >= 0 })
}

// Sin sesión las fórmulas que no caben salen sin dibujar y no se vuelve a intentar en un rato; quien tiene cuenta lo intenta
// siempre, y lo que dibuja lo ven todos.
func TestFormulaSinSesion(t *testing.T) {
	p := start(2, cpuLimit, os.Args[0])
	p.wall = time.Minute
	clock := time.Now()
	p.now = func() time.Time { return clock }
	Install(p)
	defer func() { Install(nil); p.Close() }()
	anon := authz.WithActor(tope.WithOrigin(context.Background(), "192.0.2.1"), authz.Anonymous)
	paint := func(ctx context.Context, src, want string) {
		t.Helper()
		out, err := Do(ctx, "prueba.formula-cara", []byte(src), "", func() (string, error) { return "local", nil })
		if err != nil || out != want+" "+src {
			t.Fatalf("%s: %q %v", src, out, err)
		}
	}
	// pids son los pintores vivos: un corte por procesador mata a uno.
	pids := func() (ids []int) {
		all := []*worker{<-p.slots, <-p.slots}
		for _, w := range all {
			if w != nil {
				ids = append(ids, w.cmd.Process.Pid)
			}
			p.slots <- w
		}
		slices.Sort(ids)
		return ids
	}
	paint(anon, "$x$", "sin dibujar")
	before := pids()
	paint(anon, "$x$", "sin dibujar")
	clock = clock.Add(visitKept - time.Second)
	paint(anon, "$x$", "sin dibujar")
	if after := pids(); !slices.Equal(before, after) {
		t.Fatalf("la recarga volvió a intentarlo: %v %v", before, after)
	}
	clock = clock.Add(2 * time.Second) // pasado el plazo, se intenta otra vez
	paint(anon, "$x$", "sin dibujar")
	if after := pids(); slices.Equal(before, after) {
		t.Fatalf("pasado el plazo no se intentó: %v", after)
	}
	paint(context.Background(), "$x$", "dibujado")
	paint(anon, "$x$", "dibujado")
}
