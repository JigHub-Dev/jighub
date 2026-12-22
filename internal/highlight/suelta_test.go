package highlight

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"jighub/internal/pintor"
)

// lexerLento no se puede interrumpir: sigue corriendo cuando el resaltado ya se ha rendido.
type lexerLento struct{ chroma.Lexer }

func (l lexerLento) Tokenise(o *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	time.Sleep(10 * time.Second)
	return l.Lexer.Tokenise(o, text)
}

func init() {
	pintor.Register("prueba.suelta", func(src []byte, _ string) (string, error) {
		if string(src) == "lento" {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			tokenise(ctx, lexerLento{lexers.Get("go")}, "x", []string{"x"})
		}
		return strconv.Itoa(os.Getpid()), nil
	})
}

// El binario de pruebas hace de pintor cuando lo lanza el grupo.
func TestMain(m *testing.M) {
	if os.Getenv(pintor.EnvChild) != "" {
		if err := pintor.Serve(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Un resaltado abandonado dentro del pintor no le gasta procesador a la pintada siguiente: el proceso se recicla.
func TestElResaltadoAbandonadoReciclaElPintor(t *testing.T) {
	p := pintor.StartFor(768<<20, os.Args[0])
	pintor.Install(p)
	defer func() { pintor.Install(nil); p.Close() }()
	pid := func(src string) string {
		out, err := pintor.Do(context.Background(), "prueba.suelta", []byte(src), "", func() (string, error) { return "local", nil })
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first, slow, next := pid("a"), pid("lento"), pid("b")
	if first != slow || next == slow {
		t.Fatalf("procesos %s, %s y %s: el que dejó el resaltado corriendo debía reciclarse", first, slow, next)
	}
}
