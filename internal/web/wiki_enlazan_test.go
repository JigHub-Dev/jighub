package web_test

import "testing"

func TestWikiQueEnlazaAqui(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Destino", "la enlazada", "")
	expect(t, w.get(t, wikiBase+"/destino"), 200, wikiBase+"/destino/enlazan")
	expect(t, w.get(t, wikiBase+"/destino/enlazan"), 200, "Ninguna página enlaza aquí")
	w.create(t, "Origen", "ver [[Destino]]", "")
	expect(t, w.get(t, wikiBase+"/destino/enlazan"), 200, `href="`+wikiBase+`/origen"`, "Origen")
	expect(t, w.get(t, wikiBase+"/no-existe/enlazan"), 404)
}
