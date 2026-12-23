package web_test

import "testing"

// Un patrón mal escrito dejaría su página sin freno sin que nada lo dijera.
func TestLasPaginasDelFrenoExisten(t *testing.T) {
	e := newEnv(t)
	for _, p := range e.srv.CodePagesSinRuta() {
		t.Errorf("%s está en codePages y no es una página", p)
	}
}
