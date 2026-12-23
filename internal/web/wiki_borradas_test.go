package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Restaura la cuenta que borró o quien mantiene. Quien solo lee, quien escribe pero no la borró y quien llega sin sesión
// reciben un no, y la página sigue borrada.
func TestWikiRestaurarBorradaDesdeLaWeb(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana).create(t, "Plan", "texto de ana", "")
	expect(t, w.cpost(t, wikiBase+"/plan/borrar", w.seen(t, "plan", url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
	id := w.text(t, `SELECT id::text FROM wiki_pages WHERE slug = 'plan'`)
	const trash = wikiBase + "/-/borradas"
	restore := trash + "/" + id + "/restaurar"
	yes := url.Values{"confirmo": {"si"}}
	deleted := func() bool {
		return w.count(t, `SELECT count(*) FROM wiki_pages WHERE id = $1::text::uuid AND deleted_at IS NOT NULL`, id) == 1
	}

	// Quien solo lee no ve la lista ni restaura.
	w.as(w.leo)
	expect(t, w.get(t, trash), http.StatusForbidden)
	expect(t, w.cpost(t, restore, yes), http.StatusForbidden)

	// Quien escribe pero no la borró: no le sale, y pedirla por su id es como pedir una que no existe.
	w.as(w.carla)
	if b := expect(t, w.get(t, trash), 200, "No hay páginas borradas"); strings.Contains(b, id) {
		t.Error("la lista enseña una borrada que no le toca")
	}
	expect(t, w.cpost(t, restore, yes), http.StatusNotFound)

	// Sin sesión, tampoco.
	w.as(nil)
	if res := w.cpost(t, restore, yes); res.Code == http.StatusOK || !deleted() {
		t.Errorf("sin sesión: %d", res.Code)
	}

	// Sin la confirmación no pasa nada.
	w.as(w.ana)
	expect(t, w.get(t, trash), 200, "Plan", restore)
	expect(t, w.cpost(t, restore, url.Values{}), http.StatusSeeOther)
	if !deleted() {
		t.Fatal("se restauró sin confirmar o sin permiso")
	}

	res := w.cpost(t, restore, yes)
	expect(t, res, http.StatusSeeOther)
	if got := res.Header().Get("Location"); got != wikiBase+"/plan" {
		t.Errorf("tras restaurar: %q", got)
	}
	expect(t, w.get(t, wikiBase+"/plan"), 200, "texto de ana")
	expect(t, w.cpost(t, restore, yes), http.StatusNotFound)

	// Quien la borró la restaura aunque no mantenga el proyecto, y quien mantiene restaura la que borró otra persona.
	for _, who := range []*http.Cookie{w.carla, w.ana} {
		expect(t, w.as(w.carla).cpost(t, wikiBase+"/plan/borrar", w.seen(t, "plan", url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
		expect(t, w.as(who).get(t, trash), 200, restore)
		expect(t, w.cpost(t, restore, yes), http.StatusSeeOther)
		if deleted() {
			t.Fatal("no se restauró")
		}
	}
}
