package migrate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"jighub/internal/issueimport"
)

type cut struct{}

func (cut) RoundTrip(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }

// Un origen que no contesta se distingue de uno que dice que no: solo lo primero merece volver a intentarlo más tarde.
func TestUnCorteDeRedSeDistingueDeUnaNegativa(t *testing.T) {
	p, err := Open("github", "acme/app", "", "")
	if err != nil {
		t.Fatal(err)
	}
	g := p.(*GitHub)
	g.gh.HTTP.Transport, g.gh.Hop = cut{}, cut{}
	save := func(io.Reader) error { return nil }
	for name, err := range map[string]error{
		"API":     func() error { _, err := g.Describe(context.Background()); return err }(),
		"adjunto": g.FetchFile(context.Background(), ReleaseFile{ID: "7"}, save),
	} {
		if !errors.Is(err, issueimport.ErrUnreachable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	g.gh.HTTP.Transport = saying("{")
	if _, err := g.Describe(context.Background()); errors.Is(err, issueimport.ErrUnreachable) {
		t.Errorf("una respuesta que no se entiende no es un corte: %v", err)
	}
}
