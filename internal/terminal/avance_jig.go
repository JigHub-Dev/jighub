package terminal

// Mientras jig sube o trae la historia, jh no se queda mudo: pasa a los errores lo que jig escriba en los suyos (su avance,
// {"progress":…}, dicho en claro) y, si no hay nada nuevo en un rato, dice cuánto lleva. La salida no se toca.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"jighub/internal/terminalid"
)

var (
	silencioJig = 20 * time.Second // sin nada nuevo que enseñar durante esto, jh dice cuánto lleva
	cadaAvance  = 3 * time.Second  // jig manda hasta 4 avances por segundo: no se enseñan todos

	reJWT = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
)

const (
	maxRenglonJig = 8 << 10
	maxColaJig    = 4 << 10
)

// avanceJig recibe los errores de jig. Escribe renglones enteros: partido en dos, un secreto pasaría el filtro sin verse.
type avanceJig struct {
	ingles    bool
	mu        sync.Mutex
	w         io.Writer
	resto     []byte    // renglón a medias
	cola      []byte    // lo último que dijo jig sin contar el avance: el motivo, si sale mal
	visto     time.Time // última vez que se enseñó algo
	progreso  time.Time // última vez que se enseñó un avance
	dicho     string    // ese avance
	pendiente string    // el que aún no se ha enseñado
	calla     []string  // principios de los renglones de jig que jh ya dijo con más detalle
}

func (a *avanceJig) Write(b []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range b {
		switch {
		case c == '\n' || c == '\r':
			a.renglon()
		case len(a.resto) < maxRenglonJig:
			a.resto = append(a.resto, c)
		}
	}
	return len(b), nil
}

// dice es la frase en el idioma de quien llama.
func (a *avanceJig) dice(es string) string {
	if en, ok := salidaIngles[es]; a.ingles && ok {
		return en
	}
	return es
}

func (a *avanceJig) renglon() {
	t := a.resto
	a.resto = a.resto[:0]
	if len(bytes.TrimSpace(t)) == 0 || slices.ContainsFunc(a.calla, func(c string) bool { return bytes.HasPrefix(t, []byte(c)) }) {
		return
	}
	var r struct {
		Progress *struct {
			Sent    int64 `json:"sent_bytes"`
			Objects int64 `json:"objects"`
			Of      int64 `json:"of"`
		} `json:"progress"`
	}
	if json.Unmarshal(t, &r) == nil && r.Progress != nil {
		x := r.Progress
		cuantos := fmt.Sprint(x.Objects)
		if x.Of > 0 {
			cuantos += fmt.Sprintf(a.dice(" de %d"), x.Of)
		}
		a.pendiente = fmt.Sprintf(a.dice("Subiendo: %s objetos, %.1f MB enviados"), cuantos, float64(x.Sent)/1e6)
		if (x.Of > 0 && x.Objects >= x.Of) || time.Since(a.progreso) >= cadaAvance {
			a.suelta()
		}
		return
	}
	a.suelta()
	a.cola = append(append(a.cola, t...), '\n')
	if sobra := len(a.cola) - maxColaJig; sobra > 0 {
		a.cola = a.cola[sobra+bytes.IndexByte(a.cola[sobra:], '\n')+1:] // por renglones: ni medio secreto
	}
	a.escribe(string(t))
}

// suelta enseña el avance pendiente, si dice algo distinto del último.
func (a *avanceJig) suelta() {
	if a.pendiente != "" && a.pendiente != a.dicho {
		a.dicho, a.progreso = a.pendiente, time.Now()
		a.escribe(a.pendiente)
	}
	a.pendiente = ""
}

// taparJig tapa lo que el filtro de los errores no conoce: los tokens de jig y dónde los guarda.
func taparJig(t string) string {
	t = reJWT.ReplaceAllString(t, "[oculto]")
	for _, v := range []string{"JIG_TOKEN_FILE", "JIG_HOME"} {
		if ruta := os.Getenv(v); len(ruta) >= 8 {
			t = strings.ReplaceAll(t, ruta, "[oculto]")
		}
	}
	return t
}

func (a *avanceJig) escribe(t string) {
	a.visto = time.Now()
	fmt.Fprintln(a.w, taparJig(t))
}

// latir dice cada tanto cuánto se lleva, hasta que se llame a lo que devuelve.
func (a *avanceJig) latir(haciendo string) func() {
	inicio := time.Now()
	a.visto = inicio
	fin, hecho := make(chan struct{}), make(chan struct{})
	reloj := time.NewTicker(max(min(silencioJig, cadaAvance)/4, time.Millisecond))
	go func() {
		defer close(hecho)
		defer reloj.Stop()
		for {
			select {
			case <-fin:
				return
			case <-reloj.C:
			}
			a.mu.Lock()
			if time.Since(a.progreso) >= cadaAvance {
				a.suelta()
			}
			if time.Since(a.visto) >= silencioJig {
				lleva := time.Since(inicio).Round(time.Second)
				texto := fmt.Sprintf("%d s", int(lleva/time.Second)%60)
				if lleva >= time.Minute {
					texto = fmt.Sprintf("%d min %s", int(lleva/time.Minute), texto)
				}
				a.escribe(fmt.Sprintf(a.dice("%s: sigue %s (%s)…"), terminalid.Nombre, a.dice(haciendo), texto))
			}
			a.mu.Unlock()
		}
	}()
	return func() {
		close(fin)
		<-hecho
		a.renglon() // lo que quedara sin salto de línea
		a.suelta()
	}
}

// jigConAvance es jigNeutro para lo que tarda: enseña por los errores cómo va.
func (p *peticion) jigConAvance(haciendo string, args ...string) (json.RawMessage, error) {
	return p.conAvance(haciendo, func(q *peticion) (json.RawMessage, error) { return q.jigNeutro(args...) })
}

// conAvance corre una llamada a jig enseñando cómo va.
func (p *peticion) conAvance(haciendo string, llamada func(*peticion) (json.RawMessage, error)) (json.RawMessage, error) {
	a := &avanceJig{w: p.err, calla: p.calla, ingles: p.ingles}
	q, e := *p, *p.e
	if e.Jig == nil {
		e.Jig = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
			bin, err := rutaDeJig(p.e.Var)
			if err != nil {
				return nil, err
			}
			cmd := exec.CommandContext(ctx, bin, args...)
			cmd.Dir, cmd.Env, cmd.Stderr = dir, entornoJig(ctx), a
			salida, err := cmd.Output()
			var sale *exec.ExitError
			if errors.As(err, &sale) { // jigNeutro saca de aquí el motivo cuando jig no lo da en la salida
				a.mu.Lock()
				a.renglon()
				sale.Stderr = a.cola
				a.mu.Unlock()
			}
			return salida, err
		}
	}
	q.e = &e
	defer a.latir(haciendo)()
	return llamada(&q)
}
