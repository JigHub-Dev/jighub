package pintor

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func init() {
	Register("prueba.formulas", func(src []byte, _ string) (string, error) { return string(src), nil })
	Formulas("prueba.formulas", func(src []byte) bool { return bytes.IndexByte(src, '$') >= 0 })
}

// Con todos los huecos de fórmulas tomados, lo que no lleva fórmulas se pinta y lo que las lleva no.
func TestTurnoDeFormulas(t *testing.T) {
	p := start(2, cpuLimit, os.Args[0])
	p.wall = time.Minute
	Install(p)
	defer func() { Install(nil); p.Close() }()
	paint := func(ctx context.Context, src string) (string, error) {
		return Do(ctx, "prueba.formulas", []byte(src), "", func() (string, error) { return "local", nil })
	}
	ctx := context.Background()
	held, ok := p.turn(ctx, true)
	if !ok {
		t.Fatal("no hay turno de fórmulas libre al empezar")
	}
	if _, ok := p.math.TryAcquire(ctx); ok {
		t.Fatal("caben dos con fórmulas en dos pintores")
	}
	if out, err := paint(ctx, "normal"); err != nil || out != "normal" {
		t.Fatalf("sin fórmulas: %q %v", out, err)
	}
	// Quien ya no espera (su petición se fue) recibe ocupado, sin quedarse con nada.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := paint(gone, "$x$"); !errors.Is(err, ErrBusy) {
		t.Fatalf("con fórmulas y sin hueco: %v", err)
	}
	held()
	if out, err := paint(ctx, "$y$"); err != nil || out != "$y$" {
		t.Fatalf("con fórmulas, ya libre: %q %v", out, err)
	}

	// Sin pintor para quien pide, no se queda el turno de fórmulas.
	first, _ := p.gate.TryAcquire(ctx)
	second, _ := p.gate.TryAcquire(ctx)
	short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if _, ok := p.turn(short, true); ok {
		t.Fatal("turno sin pintor libre")
	}
	mine, ok := p.math.TryAcquire(ctx)
	if !ok {
		t.Fatal("el turno de fórmulas quedó tomado")
	}
	mine()
	first()
	second()
}

// Con un solo pintor no hay a quién reservar: las fórmulas lo usan.
func TestTurnoConUnPintor(t *testing.T) {
	p := start(1, cpuLimit, os.Args[0])
	defer p.Close()
	release, ok := p.turn(context.Background(), true)
	if !ok {
		t.Fatal("con un pintor, las fórmulas no lo pueden usar")
	}
	release()
}
