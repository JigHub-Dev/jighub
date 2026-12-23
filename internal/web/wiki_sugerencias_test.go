package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

const sugBase = wikiBase + "/-/sugerencias"

// newSuggestEnv es newWikiEnv con la página «Manual» y las sugerencias encendidas por ana.
func newSuggestEnv(t *testing.T) *wikiEnv {
	t.Helper()
	w := newWikiEnv(t)
	w.create(t, "Manual", "Primera línea.", "")
	res := w.cpost(t, wikiBase+"/-/ajustes-sugerencias", url.Values{"sugerencias": {"1"}})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("encender: %d %s", res.Code, res.Body.String())
	}
	return w
}

// suggest envía un cambio de «Manual» como quien tenga la sesión.
func (w *wikiEnv) suggest(t *testing.T, body string) int {
	t.Helper()
	return w.cpost(t, wikiBase+"/-/sugerir", url.Values{"pagina": {"manual"}, "base": {w.rev(t, "manual")}, "titulo": {"Manual"}, "texto": {body}}).Code
}

func TestWikiSugerenciasApagadasYPermisos(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Manual", "Primera línea.", "")
	w.as(w.leo)
	expect(t, w.get(t, wikiBase+"/-/sugerir?pagina=manual"), 403, "no admite sugerencias")
	if code := w.suggest(t, "Otra línea."); code != 403 {
		t.Fatalf("apagadas: %d", code)
	}
	if res := w.anon(t, wikiBase+"/-/sugerir"); res.Code == http.StatusOK {
		t.Fatal("sin cuenta se puede abrir el formulario")
	}
	// Encenderlas es de quien mantiene.
	for _, c := range []*http.Cookie{w.leo, w.carla} {
		if res := w.as(c).cpost(t, wikiBase+"/-/ajustes-sugerencias", url.Values{"sugerencias": {"1"}}); res.Code != 403 {
			t.Fatalf("encender sin mantener: %d", res.Code)
		}
	}
	if res := w.as(w.ana).cpost(t, wikiBase+"/-/ajustes-sugerencias", url.Values{"sugerencias": {"1"}}); res.Code != http.StatusSeeOther {
		t.Fatalf("encender: %d", res.Code)
	}
	// Quien ya puede editar no sugiere: va a editar.
	if res := w.as(w.carla).get(t, wikiBase+"/-/sugerir?pagina=manual"); res.Code != http.StatusFound {
		t.Fatalf("carla: %d", res.Code)
	}
	expect(t, w.as(w.leo).get(t, wikiBase+"/manual"), 200, "Sugerir un cambio")
	// Quien está bloqueado en el proyecto tampoco.
	w.sql(t, `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, w.project.ID, mustUser(t, w.env, "leo").ID)
	if code := w.suggest(t, "Otra línea."); code != 403 {
		t.Fatalf("bloqueado: %d", code)
	}
}

func TestWikiSugerenciaSeAceptaConAutoria(t *testing.T) {
	w := newSuggestEnv(t)
	w.as(w.leo)
	expect(t, w.get(t, wikiBase+"/-/sugerir?pagina=manual"), 200, "Enviar sugerencia", "Primera línea.")
	res := w.cpost(t, wikiBase+"/-/sugerir", url.Values{"pagina": {"manual"}, "base": {w.rev(t, "manual")}, "titulo": {"Manual"},
		"texto": {"Primera línea.\nSegunda línea."}, "motivo": {"faltaba"}})
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != sugBase+"/1" {
		t.Fatalf("sugerir: %d %s", res.Code, res.Header().Get("Location"))
	}
	if got := w.body(t, "manual"); got != "Primera línea." {
		t.Fatalf("la página cambió al sugerir: %q", got)
	}
	expect(t, w.get(t, sugBase+"/1"), 200, "Segunda línea.", "faltaba", "Retirar mi sugerencia")
	// Aviso a quien mantiene, sin correo y sin el título de la página.
	if n := w.count(t, `SELECT count(*) FROM notifications WHERE kind = 'wiki-sugerencia' AND user_id <> $1 AND emailed_at IS NOT NULL
		AND title NOT LIKE '%Manual%'`, mustUser(t, w.env, "leo").ID); n != 1 {
		t.Fatalf("avisos a quien mantiene: %d", n)
	}
	// Nadie más la ve.
	if _, err := w.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "eva"}); err != nil {
		t.Fatal(err)
	}
	eva := w.loginAs(t, "eva")
	for _, c := range []*http.Cookie{eva, w.carla} {
		if res := w.as(c).get(t, sugBase+"/1"); res.Code != 404 {
			t.Fatalf("la ve quien no debe: %d", res.Code)
		}
	}
	if b := expect(t, w.as(eva).get(t, sugBase), 200, "No hay sugerencias"); strings.Contains(b, "Cambio en Manual") {
		t.Fatal("la lista enseña lo de otra persona")
	}
	accept := url.Values{"base": {w.rev(t, "manual")}}
	if res := w.as(w.carla).cpost(t, sugBase+"/1/aceptar", accept); res.Code != 403 {
		t.Fatalf("acepta quien no mantiene: %d", res.Code)
	}
	expect(t, w.as(w.ana).get(t, sugBase+"/1"), 200, "Aceptar", "Rechazar", "Segunda línea.")
	if res := w.cpost(t, sugBase+"/1/aceptar", accept); res.Code != http.StatusSeeOther {
		t.Fatalf("aceptar: %d %s", res.Code, res.Body.String())
	}
	if got := w.body(t, "manual"); got != "Primera línea.\nSegunda línea." {
		t.Fatalf("texto tras aceptar: %q", got)
	}
	if by := w.text(t, `SELECT author_name FROM wiki_revisions ORDER BY created_at DESC LIMIT 1`); by != "leo" {
		t.Fatalf("la versión la firma %q", by)
	}
	if got := w.text(t, `SELECT state || '|' || body || '|' || decided_name FROM wiki_suggestions WHERE number = 1`); got != "aceptada||ana" {
		t.Fatalf("estado: %q", got)
	}
	if res := w.cpost(t, sugBase+"/1/aceptar", accept); res.Code != 409 {
		t.Fatalf("aceptar dos veces: %d", res.Code)
	}
}

func TestWikiSugerenciaRechazoPaginaNuevaYBorrado(t *testing.T) {
	w := newSuggestEnv(t)
	w.as(w.leo)
	res := w.cpost(t, wikiBase+"/-/sugerir", url.Values{"titulo": {"Preguntas"}, "texto": {"Texto propuesto."}})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("página nueva: %d %s", res.Code, res.Body.String())
	}
	if res := w.cpost(t, wikiBase+"/-/sugerir", url.Values{"titulo": {"Manual"}, "texto": {"x"}}); res.Code != 409 {
		t.Fatalf("título que ya existe: %d", res.Code)
	}
	if res := w.as(w.ana).cpost(t, sugBase+"/1/rechazar", url.Values{"motivo": {""}}); res.Code != 422 {
		t.Fatalf("sin motivo: %d", res.Code)
	}
	if res := w.cpost(t, sugBase+"/1/rechazar", url.Values{"motivo": {"ya está contado"}}); res.Code != http.StatusSeeOther {
		t.Fatalf("rechazar: %d", res.Code)
	}
	expect(t, w.as(w.leo).get(t, sugBase+"/1"), 200, "ya está contado", "Texto propuesto.", "Borrar el texto")
	if res := w.cpost(t, sugBase+"/1/retirar", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatalf("borrar el texto: %d", res.Code)
	}
	if n := w.count(t, `SELECT count(*) FROM wiki_suggestions WHERE body <> ''`); n != 0 {
		t.Fatalf("el texto sigue guardado")
	}
}

func TestWikiSugerenciaPaginaQueCambiaYPaginaBorrada(t *testing.T) {
	w := newSuggestEnv(t)
	if code := w.as(w.leo).suggest(t, "Texto de leo."); code != http.StatusSeeOther {
		t.Fatalf("sugerir: %d", code)
	}
	w.as(w.ana)
	res := w.cpost(t, wikiBase+"/manual", w.seen(t, "manual", url.Values{"titulo": {"Manual"}, "texto": {"Texto de ana."}}))
	if res.Code != http.StatusSeeOther {
		t.Fatalf("editar: %d %s", res.Code, res.Body.String())
	}
	expect(t, w.get(t, sugBase+"/1"), 200, "La página cambió después")
	accept := url.Values{"base": {w.rev(t, "manual")}}
	if res := w.cpost(t, sugBase+"/1/aceptar", accept); res.Code != 409 {
		t.Fatalf("aceptar sin confirmar el reemplazo: %d", res.Code)
	}
	// Con la página borrada, quien no modera no ve su texto ni el título.
	w.sql(t, `UPDATE wiki_pages SET deleted_at = now() WHERE slug = 'manual'`)
	if b := expect(t, w.as(w.leo).get(t, sugBase+"/1"), 200); strings.Contains(b, "Texto de ana.") || strings.Contains(b, "Cambio en Manual") {
		t.Fatal("se ve lo de una página borrada")
	}
}

func TestWikiSugerenciasTopePorCuenta(t *testing.T) {
	w := newSuggestEnv(t)
	w.as(w.leo)
	for _, x := range []string{"a", "b", "c", "d", "e"} {
		if code := w.suggest(t, "Cambio "+x); code != http.StatusSeeOther {
			t.Fatalf("sugerencia %s: %d", x, code)
		}
	}
	if code := w.suggest(t, "Cambio f"); code != 409 {
		t.Fatalf("la sexta: %d", code)
	}
}
