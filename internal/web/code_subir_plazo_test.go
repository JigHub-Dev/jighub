package web

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"jighub/internal/espacio"
)

// Una vez llegado todo, leer otra vez no repone el plazo de la conexión.
func TestElPlazoNoSeReponeTrasElFinal(t *testing.T) {
	set := 0
	p := &pacedReader{r: strings.NewReader("hola"), start: time.Now(), now: time.Now, deadline: func(time.Time) error { set++; return nil }}
	if b, err := io.ReadAll(p); err != nil || string(b) != "hola" {
		t.Fatalf("%q %v", b, err)
	}
	before := set
	for range 3 {
		if n, err := p.Read(make([]byte, 8)); n != 0 || err != io.EOF {
			t.Fatalf("%d %v", n, err)
		}
	}
	if set != before {
		t.Fatalf("el plazo se repuso %d veces después del final", set-before)
	}
}

// Un jig que no contesta a tiempo al medir el espacio no se confunde con un envío lento: aquel se registra.
func TestUnJigLentoNoEsUnEnvioLento(t *testing.T) {
	if attachTooSlow(fmt.Errorf("%w: jig: %w", espacio.ErrUnmeasured, os.ErrDeadlineExceeded)) {
		t.Error("jig lento tomado por envío lento")
	}
	if !attachTooSlow(os.ErrDeadlineExceeded) || !attachTooSlow(errUploadSlow) {
		t.Error("el envío lento dejó de reconocerse")
	}
}
