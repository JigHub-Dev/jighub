//go:build linux || darwin

package md

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"jighub/internal/highlight"
	"jighub/internal/pintor"
	"jighub/internal/tope"
)

func childrenCPU(t *testing.T) time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// Con un solo pintor, lo pesado de verdad (fórmulas, código y las dos cosas juntas) no le saca más de 1 s de procesador, y
// las fórmulas siguen saliendo a medias en vez de tumbar el documento.
func TestPintorUnicoDocumentosPesados(t *testing.T) {
	var formulas, code strings.Builder
	for i := range 60 {
		fmt.Fprintf(&formulas, "$$\\def\\a{\\sqrt{\\frac{x}{y}}}\\def\\b{\\a\\a\\a\\a\\a\\a\\a\\a}%s %d$$\n\n", strings.Repeat(`\b`, 20), i)
	}
	// Código sin marcas de markdown, justo por debajo de lo que se pinta: lo que se mide es el resaltado.
	const line = "var total = base + extra - 1; if x == \"s\" { return y + 'q'; } // nota\n"
	for i := range 20 {
		fmt.Fprintf(&code, "```javascript\n// %d\n%s```\n\n", i, strings.Repeat(line, 20<<10/len(line)))
	}
	big := strings.Repeat(line, highlight.MaxBytes/len(line))
	// pinta lanza el pintor único, pinta y devuelve el procesador que gastaron sus procesos.
	pinta := func(f func()) time.Duration {
		from := childrenCPU(t)
		p := pintor.StartFor(tope.MinLimit, os.Args[0])
		pintor.Install(p)
		f()
		pintor.Install(nil)
		p.Close()
		return childrenCPU(t) - from
	}
	render := func(src string) (string, error) { return RenderRich([]byte(src), nil) }
	warm := func() {
		time.Sleep(time.Second) // que el arranque del hijo acabe
		if _, err := render("x"); err != nil {
			t.Fatal(err)
		}
	}
	base := pinta(warm)
	for name, paint := range map[string]func(){
		"fórmulas": func() {
			out, err := render(formulas.String())
			if (err != nil && !errors.Is(err, errLate)) || !strings.Contains(out, "<math") { // lo que no dio tiempo llega con errLate
				t.Errorf("fórmulas: debían salir a medias: %v %.200s", err, out)
			}
		},
		"bloques de código": func() {
			if out, _ := render(code.String()); !strings.Contains(out, "hl-") && !strings.Contains(out, PlainNotice) && !strings.Contains(out, unformatted) {
				t.Errorf("bloques de código: ni resaltado ni dicho: %.300s", out)
			}
		},
		"fórmulas y código": func() { _, _ = render(formulas.String() + code.String()) },
		"archivo de código": func() { highlight.Lines(context.Background(), "a.js", []byte(big)) },
	} {
		spent := pinta(func() { warm(); paint() }) - base
		t.Logf("%s: %v de procesador (arranque %v)", name, spent, base)
		// El margen es el del proceso que repone al muerto, que llega a arrancar.
		if spent > time.Second+base+200*time.Millisecond {
			t.Errorf("%s: %v de procesador en el pintor único", name, spent)
		}
	}
}
