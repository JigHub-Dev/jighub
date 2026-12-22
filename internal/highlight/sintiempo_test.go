package highlight

import (
	"context"
	"errors"
	"testing"

	"github.com/alecthomas/chroma/v2"
)

// lento no contesta hasta que se le suelta; roto falla siempre.
type lento struct {
	chroma.Lexer
	free chan struct{}
}

func (l lento) Tokenise(*chroma.TokeniseOptions, string) (chroma.Iterator, error) {
	<-l.free
	return nil, errors.New("tarde")
}
func (l lento) Config() *chroma.Config                         { return &chroma.Config{Name: "lento"} }
func (l lento) SetRegistry(*chroma.LexerRegistry) chroma.Lexer { return l }

// No dar tiempo caduca; no poder con el texto, no.
func TestSinTiempoCaduca(t *testing.T) {
	free := make(chan struct{})
	res := tokenise(context.Background(), lento{free: free}, "x", []string{"x"})
	if !res.Slow || !res.Plain || res.Busy || res.Lasts() != SlowKept {
		t.Errorf("sin tiempo: %+v", res)
	}
	close(free)
	res = tokenise(context.Background(), lento{free: free}, "x", []string{"x"})
	if res.Slow || !res.Plain || res.Lasts() != 0 {
		t.Errorf("lexer que falla: %+v", res)
	}
}
