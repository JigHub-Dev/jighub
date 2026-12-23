package web_test

import (
	"strings"
	"testing"
)

func TestWikiPantallaDeEnlacesRotos(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Guía", "Todo bien", "")
	w.create(t, "Índice", "Ver [[Guía]], [[Claves]] y [mal](Guia.md)", "")
	expect(t, w.get(t, wikiBase), 200, wikiBase+"/-/enlaces")
	b := expect(t, w.get(t, wikiBase+"/-/enlaces"), 200, "Enlaces rotos", "[[Claves]]", "Guia.md", "Quizá es", wikiBase+"/indice/editar")
	if strings.Contains(b, "[[Guía]]") {
		t.Error("da por roto un enlace bueno")
	}
	// Quien solo lee lo ve, sin enlaces para editar.
	b = expect(t, w.as(w.leo).get(t, wikiBase+"/-/enlaces"), 200, "[[Claves]]")
	if strings.Contains(b, "/indice/editar") {
		t.Error("ofrece editar a quien no puede")
	}
}
