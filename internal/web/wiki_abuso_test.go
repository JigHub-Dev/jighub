package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var helpDialog = regexp.MustCompile(`(?s)<dialog id="ayuda".*?</dialog>`)

func TestWikiPaginaOcultaNoSeRevela(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Secreto", "Lo que se ocultó.", "")
	w.create(t, "Portada", "Ver [[Secreto]].", "")
	ana := mustUser(t, w.env, "ana")
	w.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_id, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, $1, 'ana' FROM conv_comments WHERE id = (SELECT comment_id FROM wiki_pages WHERE slug = 'secreto')`, ana.ID)
	comment := w.text(t, `SELECT comment_id::text FROM wiki_pages WHERE slug = 'secreto'`)

	w.as(w.carla)
	// La respuesta es la de una página que nunca se escribió: nada en ella la distingue.
	b := expect(t, w.get(t, wikiBase+"/secreto"), http.StatusNotFound)
	never := expect(t, w.get(t, wikiBase+"/nuncaje"), http.StatusNotFound)
	same := func(body, slug string) string {
		return scriptNonce.ReplaceAllString(strings.ReplaceAll(body, slug, "X"), `nonce=""`) // el nonce cambia en cada respuesta
	}
	if same(b, "secreto") != same(never, "nuncaje") {
		t.Error("la respuesta de una oculta se distingue de la de una que no existe")
	}
	// La ayuda de atajos va en todas las páginas y habla de «ocultar la autoría»: fuera de ella, ni la palabra.
	if strings.Contains(helpDialog.ReplaceAllString(b, ""), "oculta") {
		t.Error("la respuesta dice que está oculta")
	}
	// Ni por su número ni por un enlace a ella.
	if res := w.get(t, wikiBase+"/-/p/1"); strings.Contains(res.Header().Get("Location"), "secreto") {
		t.Errorf("el número da la dirección: %q", res.Header().Get("Location"))
	}
	expect(t, w.get(t, wikiBase+"/portada"), 200, "wiki-falta")

	// Crear con ese título funciona: es la nueva la que lleva un final. La oculta no se toca.
	suffixed := regexp.MustCompile(`^` + wikiBase + `/(secreto-[0-9a-f]{8})$`)
	landed := func(res string) string {
		t.Helper()
		m := suffixed.FindStringSubmatch(res)
		if m == nil {
			t.Fatalf("dirección sin final: %q", res)
		}
		return m[1]
	}
	res := w.cpost(t, wikiBase, url.Values{"titulo": {"Secreto"}, "texto": {"Nueva."}})
	expect(t, res, http.StatusSeeOther)
	created := landed(res.Header().Get("Location"))
	if got := w.body(t, created); got != "Nueva." {
		t.Errorf("la nueva: %q", got)
	}

	// Cambiar mayúsculas no le quita ni le cambia el final.
	res = w.cpost(t, wikiBase+"/"+created, w.seen(t, created, url.Values{"titulo": {"SECRETO"}, "texto": {"Nueva."}}))
	expect(t, res, http.StatusSeeOther)
	if got := landed(res.Header().Get("Location")); got != created {
		t.Errorf("cambió de dirección: %q -> %q", created, got)
	}

	// Renombrar a ese título, igual.
	w.create(t, "Borrador", "Otra.", "")
	res = w.cpost(t, wikiBase+"/borrador", w.seen(t, "borrador", url.Values{"titulo": {"Secreto"}, "texto": {"Otra."}}))
	expect(t, res, http.StatusSeeOther)
	if got := landed(res.Header().Get("Location")); got == created || w.body(t, got) != "Otra." {
		t.Errorf("renombrada: %q", got)
	}
	if got := w.body(t, "secreto"); got != "Lo que se ocultó." {
		t.Errorf("se tocó la oculta: %q", got)
	}

	// Restaurarla la devuelve a la dirección que tenía.
	expect(t, w.as(w.ana).get(t, wikiBase+"/secreto"), 200, "oculta por moderación", "/comentarios/"+comment+"/mostrar")
	res = w.cpost(t, "/equipo/jig/comentarios/"+comment+"/mostrar", url.Values{"volver": {wikiBase + "/secreto"}})
	expect(t, res, http.StatusSeeOther)
	if to := res.Header().Get("Location"); !strings.HasPrefix(to, wikiBase+"/secreto#") {
		t.Errorf("tras restaurar: %q", to)
	}
	expect(t, w.as(w.carla).get(t, wikiBase+"/secreto"), 200, "Lo que se ocultó.")
}

func TestWikiTopesDeBorradasYDirecciones(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Inicio", "Texto.", "")
	w.as(w.ana)

	// Renombrar en bucle no acumula direcciones sin fin.
	slug := "inicio"
	for i := range 23 {
		title := "Nombre " + strconv.Itoa(i)
		expect(t, w.cpost(t, wikiBase+"/"+slug, w.seen(t, slug, url.Values{"titulo": {title}, "texto": {"Texto."}})), http.StatusSeeOther)
		slug = "nombre-" + strconv.Itoa(i)
	}
	if n := w.count(t, `SELECT count(*) FROM wiki_aliases`); n != 20 {
		t.Errorf("direcciones viejas: %d", n)
	}

	// Las borradas cuentan para el tope hasta que se elimina su texto; entonces no queda fila.
	w.sql(t, `INSERT INTO wiki_pages (project_id, number, slug, title, comment_id, rev, deleted_at)
		SELECT project_id, 1000 + g, 'x' || g, 'x', comment_id, 1, now() FROM wiki_pages, generate_series(1, 499) g WHERE slug = $1`, slug)
	expect(t, w.cpost(t, wikiBase, url.Values{"titulo": {"Otra"}, "texto": {"y"}}), http.StatusConflict, "500")
	w.sql(t, `DELETE FROM wiki_pages WHERE number > 1000`)
	id := w.text(t, `SELECT comment_id::text FROM wiki_pages WHERE slug = $1`, slug)
	w.sql(t, `UPDATE wiki_pages SET deleted_at = now() WHERE slug = $1`, slug)
	w.sql(t, `UPDATE conv_comments SET body = '', deleted_at = now(), purged_at = now() WHERE id = $1::text::uuid`, id)
	if n := w.count(t, `SELECT count(*) FROM wiki_pages`); n != 0 {
		t.Errorf("quedan filas de la página eliminada: %d", n)
	}
}
