//go:build ataque && unix

package md

// Bombas de HTML en un README, por el pintor de verdad y con sus límites (128 MB y 2 s de procesador por pintada).

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAtaqueHTMLDeReadme(t *testing.T) {
	SetImageProxy(testProxy)
	withPool(t, os.Args[0])
	var attrs, formatting strings.Builder
	for i := range 60_000 {
		fmt.Fprintf(&attrs, " a%d", i)
	}
	for i := range 32 {
		fmt.Fprintf(&formatting, "<b title=%d>", i)
	}
	cases := map[string]string{
		"anidado":            strings.Repeat("<div>", 100_000),
		"formato sin cerrar": formatting.String() + strings.Repeat("\n\n<p>x", 60_000),
		"atributos":          "<div" + attrs.String() + ">x</div>",
		"muchas etiquetas":   strings.Repeat("<span></span>", 39_000),
		"tabla y formato":    "<table>" + strings.Repeat("<b><tr><a>", 40_000),
		"cierres sueltos":    strings.Repeat("</div></p>", 50_000),
		"adopción":           strings.Repeat("<a><b><i><div></a></b></i>", 19_000),
		"srcset":             `<picture><source srcset="` + strings.Repeat("a.png 1x,", 55_000) + `"></picture>`,
		"apóstrofos":         "<b>x</b>\n\n" + strings.Repeat("'", 500_000),
		"título enorme":      `<b title="` + strings.Repeat("&", 400_000) + `">x</b>`,
		"desplegables":       strings.Repeat("<details>\n\n> x\n\n", 20_000),
		"pasa del tamaño":    "<b>x</b>" + strings.Repeat("a", 600<<10),
	}
	for name, src := range cases {
		start := time.Now()
		out, err := RenderReadme([]byte(src), readmeOpts)
		if d := time.Since(start); d > readmeWait+time.Second {
			t.Errorf("%s: la petición esperó %v", name, d)
		}
		if err != nil && !errors.Is(err, ErrBusy) {
			t.Errorf("%s: %v", name, err)
		}
		if len(out) > maxOutput+maxPlain {
			t.Errorf("%s: %d bytes", name, len(out))
		}
		assertSafe(t, name, out)
	}
	// Lo que quedó pintándose detrás termina solo.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		out, err := RenderReadme([]byte("<kbd>sigue</kbd>"), readmeOpts)
		if err == nil && strings.Contains(out, "<kbd>sigue</kbd>") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("después de las bombas: %v %s", err, out)
		}
	}
}
