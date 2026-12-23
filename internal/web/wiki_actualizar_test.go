package web_test

import (
	"net/url"
	"testing"
)

func TestWikiActualizarEnlacesTrasRenombrar(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Arranque", "cómo se arranca", "")
	w.create(t, "Origen", "ver [[Arranque]]", "")
	res := w.cpost(t, wikiBase+"/arranque", w.seen(t, "arranque", url.Values{"titulo": {"Guía de inicio"}, "texto": {"cómo se arranca"}}))
	expect(t, res, 303)
	expect(t, w.get(t, wikiBase+"/arranque"), 302)
	expect(t, w.get(t, wikiBase+"/guia-de-inicio/enlazan"), 200, "Actualizar los enlaces", "Origen")
	expect(t, w.cpost(t, wikiBase+"/guia-de-inicio/actualizar-enlaces", url.Values{}), 303)
	body := w.text(t, `SELECT c.body FROM wiki_pages p JOIN conv_comments c ON c.id = p.comment_id WHERE p.project_id = $1 AND p.slug = 'origen'`, w.project.ID)
	if body != "ver [[Guía de inicio]]" {
		t.Errorf("texto: %q", body)
	}
}
