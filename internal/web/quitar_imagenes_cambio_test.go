package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Quien modera quita las imágenes de un comentario y de la descripción de un cambio; quien no, ni ve el botón ni puede.
func TestQuitarImagenesDeUnCambio(t *testing.T) {
	w := newWikiEnv(t, conImagenes)
	const cambio = "/equipo/jig/cambio/1"

	id, md := w.as(w.carla).subida(t)
	expect(t, w.cpost(t, cambio+"/comentarios", url.Values{"body": {"Mira " + md}}), 303)
	did, dmd := w.as(w.ana).subida(t)
	expect(t, w.cpost(t, cambio+"/descripcion", url.Values{"body": {"Así quedó " + dmd}}), 303)

	for _, image := range []string{id, did} {
		cid := w.text(t, `SELECT comment_id::text FROM issue_images WHERE id = '`+image+`'`)
		action := "/equipo/jig/comentarios/" + cid + "/quitar-imagenes"
		left := `SELECT count(*) FROM issue_images WHERE id = '` + image + `'`

		if strings.Contains(body(w.as(w.carla).get(t, cambio)), action) {
			t.Error("quien no modera ve el botón")
		}
		w.cpost(t, action, url.Values{})
		if w.count(t, left) != 1 {
			t.Fatal("quien no modera quitó la imagen")
		}
		if !strings.Contains(body(w.as(w.ana).get(t, cambio)), action) {
			t.Error("quien modera no ve el botón")
		}
		expect(t, w.cpost(t, action, url.Values{}), 303)
		if w.count(t, left) != 0 {
			t.Fatal("quien modera no pudo quitarla")
		}
	}
}
