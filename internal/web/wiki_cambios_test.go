package web_test

import (
	"net/url"
	"testing"
)

func TestWikiCambiosRecientes(t *testing.T) {
	w := newWikiEnv(t)
	expect(t, w.get(t, wikiBase+"/-/cambios"), 200, "Todavía no hay cambios")
	w.create(t, "Uno", "primero", "")
	first := w.rev(t, "uno")
	expect(t, w.cpost(t, wikiBase+"/uno", w.seen(t, "uno", url.Values{"titulo": {"Uno"}, "texto": {"segundo"}, "motivo": {"corrige el dato"}})), 303)
	expect(t, w.get(t, wikiBase), 200, wikiBase+"/-/cambios")
	expect(t, w.get(t, wikiBase+"/-/cambios"), 200, "corrige el dato", "Página nueva", "Ver qué cambió",
		wikiBase+"/uno/comparar?de="+first+"&amp;a="+w.rev(t, "uno"))
}
