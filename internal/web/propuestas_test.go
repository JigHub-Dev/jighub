package web_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// postForm envía un formulario del mismo origen con la sesión del entorno.
func (e *env) postForm(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// postSeen es postForm desde un navegador al que ya se le pintó el diff de la versión que manda el formulario.
func (e *env) postSeen(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
		r.AddCookie(e.seen(t, form.Get("version")))
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// seen es la galleta que deja el diff pintado a la cuenta de la sesión actual.
func (e *env) seen(t *testing.T, version string) *http.Cookie {
	t.Helper()
	u, err := e.service.UserFor(context.Background(), e.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "jh_vista", Value: u.ID.String() + ":" + version}
}

func TestProposalsTrunksReleasesPages(t *testing.T) {
	e := newEnv(t)
	e.login(t)

	// Propuestas: lista vacía, formulario, crear, página, archivos, diff y versiones.
	w := e.get(t, "/equipo/jig/propuestas")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Todavía no hay propuestas") {
		t.Fatalf("lista de propuestas: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
	w = e.get(t, "/equipo/jig/propuestas/nueva")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Proponer el cambio") {
		t.Fatalf("formulario: %d", w.Code)
	}
	w = e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "descripcion": {"Cuenta **cómo**."}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/propuestas/1" {
		t.Fatalf("crear: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String()[:min(len(w.Body.String()), 500)])
	}
	w = e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Mala"}, "modo": {"archivo"}, "ruta": {"../x", "", ""}, "contenido": {"x", "", ""}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "ruta no permitida") {
		t.Fatalf("una ruta mala se rechaza con el motivo: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 200)])
	}
	w = e.get(t, "/equipo/jig/propuestas/1")
	b := w.Body.String()
	for _, want := range []string{"Una guía", "Unir al tronco", "autoría delegada", "docs/guia.md", "Entra limpia en el tronco", "Verificación previa"} {
		if w.Code != 200 || !strings.Contains(b, want) {
			t.Fatalf("propuesta: falta %q (código %d)", want, w.Code)
		}
	}
	archivos := e.get(t, "/equipo/jig/propuestas/1/archivos").Body.String()
	if !strings.Contains(archivos, `data-island="diff"`) {
		t.Fatal("falta la isla del diff de la propuesta")
	}
	// La propuesta guarda lo visto en sus propias rutas (propuestas_vistos.go).
	if !strings.Contains(archivos, `data-vistos="/equipo/jig/propuestas/1/vistos.json?v=`) {
		t.Fatal("la propuesta debe pedir sus archivos vistos")
	}
	w = e.get(t, "/equipo/jig/propuestas/1/diff.json")
	if b = w.Body.String(); w.Code != 200 || !strings.Contains(b, `"path":"docs/guia.md"`) || !strings.Contains(b, "propuesta #1") {
		t.Fatalf("diff.json: %d %s", w.Code, b)
	}
	if w = e.get(t, "/equipo/jig/propuestas/1/cambio/1/comentarios.json"); w.Code != 200 || !strings.Contains(w.Body.String(), `"threads"`) {
		t.Fatalf("comentarios.json: %d", w.Code)
	}
	// Las acciones de un comentario de línea cuelgan de la propuesta, como las pide la isla del diff.
	w = e.postForm(t, "/equipo/jig/propuestas/1/cambio/1/comentarios", url.Values{"body": {"Esta línea"}, "path": {"docs/guia.md"}, "side": {"new"}, "line": {"1"}})
	_, id, found := strings.Cut(e.get(t, "/equipo/jig/propuestas/1/cambio/1/comentarios.json").Body.String(), `"id":"`)
	if !found {
		t.Fatalf("sin hilo de línea: %d %s", w.Code, w.Body.String())
	}
	base := "/equipo/jig/propuestas/1/comentarios/" + id[:36]
	for _, c := range []struct {
		accion string
		form   url.Values
	}{{"editar", url.Values{"body": {"Esta otra"}}}, {"reaccion", url.Values{"emoji": {"+1"}}}, {"resolver", url.Values{}}} {
		if w = e.postForm(t, base+"/"+c.accion, c.form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d %s", c.accion, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+base+"/resolver", strings.NewReader(`{"resolved":false}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Esta otra") {
		t.Fatalf("la isla debe recibir el hilo de la propuesta: %d %s", rec.Code, rec.Body.String())
	}
	if w = e.get(t, base+"/historial"); w.Code != 200 || !strings.Contains(w.Body.String(), "/equipo/jig/propuestas/1#c-") {
		t.Fatalf("historial: %d", w.Code)
	}
	if w = e.postForm(t, base+"/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}

	if w = e.get(t, "/equipo/jig/propuestas/1/versiones"); w.Code != 200 || !strings.Contains(w.Body.String(), "Versión 1") {
		t.Fatalf("versiones de la propuesta: %d", w.Code)
	}
	if w = e.get(t, "/equipo/jig/propuestas/99"); w.Code != 404 {
		t.Fatalf("propuesta inexistente: %d", w.Code)
	}
	w = e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"Me gusta"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d", w.Code)
	}
	if !strings.Contains(e.get(t, "/equipo/jig/propuestas/1").Body.String(), "Me gusta") {
		t.Fatal("el comentario no aparece")
	}
	if w = e.get(t, "/equipo/jig/propuestas"); !strings.Contains(w.Body.String(), "Una guía") {
		t.Fatalf("la propuesta no sale en la lista")
	}
	// Borrador: se sube con la casilla, no se une (422 con el porqué) hasta marcarla lista, y sale en su filtro.
	w = e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Aún no"}, "modo": {"archivo"}, "ruta": {"docs/b.md", "", ""}, "contenido": {"b\n", "", ""}, "borrador": {"1"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/propuestas/2" {
		t.Fatalf("crear borrador: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
	b = e.get(t, "/equipo/jig/propuestas/2").Body.String()
	for _, want := range []string{"Borrador", "Es un borrador", "Lista para revisión"} {
		if !strings.Contains(b, want) {
			t.Fatalf("el borrador no dice %q", want)
		}
	}
	if w = e.postSeen(t, "/equipo/jig/propuestas/2/unir", url.Values{"version": {"1"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "es un borrador") {
		t.Fatalf("unir un borrador: %d", w.Code)
	}
	if b = e.get(t, "/equipo/jig/propuestas?q=is:borrador").Body.String(); !strings.Contains(b, "Aún no") || strings.Contains(b, "Una guía") {
		t.Fatal("el filtro is:borrador debe traer solo el borrador")
	}
	if b = e.get(t, "/equipo/jig/propuestas?autor=yo").Body.String(); !strings.Contains(b, "Una guía") {
		t.Fatal("«Mis propuestas» (?autor=yo) debe traer las del usuario")
	}
	if b = e.get(t, "/equipo/jig/propuestas?q=etiqueta:nada").Body.String(); !strings.Contains(b, "Esa etiqueta no existe") {
		t.Fatal("una etiqueta inexistente se dice")
	}
	if w = e.postForm(t, "/equipo/jig/propuestas/2/lista", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("marcar lista: %d", w.Code)
	}
	if b = e.get(t, "/equipo/jig/propuestas/2").Body.String(); strings.Contains(b, "Es un borrador") || !strings.Contains(b, "Volver a borrador") {
		t.Fatal("tras marcarla lista ya no es borrador")
	}
	e.postForm(t, "/equipo/jig/propuestas/2/cerrar", url.Values{})

	// Sin decir qué versión se revisó, o diciendo una que ya no es, no se une: la página enseña la de ahora.
	for _, v := range []url.Values{{"version": {"7"}}} {
		if w = e.postSeen(t, "/equipo/jig/propuestas/1/unir", v); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "va por la versión 1") {
			t.Fatalf("unir sin la versión revisada %v: %d", v, w.Code)
		}
	}
	if !strings.Contains(e.get(t, "/equipo/jig/propuestas/1").Body.String(), `name="version" value="1"`) {
		t.Fatal("el formulario de unir no lleva la versión revisada")
	}

	// Un choque al unir se cuenta archivo por archivo, con qué hacer después.
	lastJigd.landFail = &jigd.Error{Code: "Conflict", Message: "choca", Details: json.RawMessage(`{"reason":"merge","tip":3,"conflicts":[{"path":"docs/guia.md","base_hash":"","mine_hash":"a","theirs_hash":"b","txs":[2]}]}`)}
	w = e.postSeen(t, "/equipo/jig/propuestas/1/unir", url.Values{"version": {"1"}})
	b = w.Body.String()
	for _, want := range []string{"No se unió: la propuesta ya no entra limpia sobre @3", "Archivos que chocan", "docs/guia.md", "crearon este archivo con contenido distinto", `href="/equipo/jig/cambio/2"`, "Sube una versión nueva"} {
		if w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusConflict || !strings.Contains(b, want) {
			t.Fatalf("choque al unir: falta %q (código %d)", want, w.Code)
		}
	}
	lastJigd.landFail = nil

	// Cerrar y reabrir.
	if w = e.postForm(t, "/equipo/jig/propuestas/1/cerrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("cerrar: %d", w.Code)
	}
	if b = e.get(t, "/equipo/jig/propuestas/1").Body.String(); !strings.Contains(b, "Cerrada sin unir") || !strings.Contains(b, `propuestas/1/reabrir"`) {
		t.Fatal("no dice que está cerrada ni ofrece reabrirla")
	}
	if w = e.postForm(t, "/equipo/jig/propuestas/1/reabrir", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("reabrir: %d", w.Code)
	}
	if b = e.get(t, "/equipo/jig/propuestas/1").Body.String(); strings.Contains(b, "Cerrada sin unir") || !strings.Contains(b, "Unir al tronco") {
		t.Fatal("tras reabrirla vuelve a estar abierta")
	}

	// El formulario de una versión nueva lleva el cambio y la versión de los que partió.
	b = e.get(t, "/equipo/jig/propuestas/1/actualizar").Body.String()
	for _, want := range []string{`name="base" value=`, `name="version" value="1"`, `name="titulo_antes"`} {
		if !strings.Contains(b, want) {
			t.Fatalf("el formulario de actualizar no lleva %q", want)
		}
	}
	if w = e.postForm(t, "/equipo/jig/propuestas/1/actualizar", url.Values{"version": {"7"}, "modo": {"archivo"}, "ruta": {"docs/guia.md"}, "contenido": {"# Vieja\n"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "mientras editabas entró la versión 1") {
		t.Fatalf("subir sobre otra versión: %d", w.Code)
	}

	if w = e.postForm(t, "/equipo/jig/propuestas/1/actualizar", url.Values{"modo": {"archivo"}, "ruta": {"docs/guia.md"}, "contenido": {"# Sin base\n"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "le falta la versión") {
		t.Fatalf("subir sin decir de qué versión: %d", w.Code)
	}

	// Quien vio el diff de la versión 1 no une la 2 desde el resumen, aunque el formulario ya la lleve.
	if w = e.postForm(t, "/equipo/jig/propuestas/1/actualizar", url.Values{"version": {"1"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Otra guía\n", "", ""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir otra versión: %d", w.Code)
	}
	conDiffViejo := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:8080")
		r.AddCookie(e.cookie)
		r.AddCookie(e.seen(t, "1"))
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return rec
	}
	if b = conDiffViejo(http.MethodGet, "/equipo/jig/propuestas/1", nil).Body.String(); !strings.Contains(b, "Viste los cambios de la versión 1") || !strings.Contains(b, "data-visto") {
		t.Fatal("el resumen no dice que lo visto es de otra versión")
	}
	for _, path := range []string{"/equipo/jig/propuestas/1/unir", "/equipo/jig/propuestas/1/aprobar-pruebas"} {
		if w = conDiffViejo(http.MethodPost, path, url.Values{"version": {"2"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "tú revisaste la 1") {
			t.Fatalf("%s con un diff viejo: %d", path, w.Code)
		}
	}
	// Pedir el diff (lo que haría una imagen o un enlace puestos en la descripción) no cuenta como haberlo visto.
	for _, path := range []string{"/equipo/jig/propuestas/1/diff.json", "/equipo/jig/propuestas/1/diff.json?v=2"} {
		if w = e.get(t, path); strings.Contains(w.Header().Get("Set-Cookie"), "jh_vista") {
			t.Fatalf("un GET marcó la versión como vista: %q", w.Header().Get("Set-Cookie"))
		}
	}
	// Sin haber visto nada no se une ni se aprueba.
	for _, path := range []string{"/equipo/jig/propuestas/1/unir", "/equipo/jig/propuestas/1/aprobar-pruebas"} {
		if w = e.postForm(t, path, url.Values{"version": {"2"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "todavía no se ha mostrado el diff") {
			t.Fatalf("%s sin diff visto: %d", path, w.Code)
		}
	}
	// Lo que vio otra cuenta en este navegador no cuenta para esta.
	ajena := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/propuestas/1/unir", strings.NewReader("version=2"))
	ajena.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ajena.Header.Set("Origin", "http://localhost:8080")
	ajena.AddCookie(e.cookie)
	ajena.AddCookie(&http.Cookie{Name: "jh_vista", Value: "00000000-0000-0000-0000-000000000001:2"})
	otra := httptest.NewRecorder()
	if e.h.ServeHTTP(otra, ajena); otra.Code != http.StatusUnprocessableEntity || !strings.Contains(otra.Body.String(), "todavía no se ha mostrado el diff") {
		t.Fatalf("unir con lo que vio otra cuenta: %d", otra.Code)
	}
	marcar := func(origin, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/propuestas/1/visto", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.AddCookie(e.cookie)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return rec
	}
	if w = marcar("https://otro.example", `{"version":2}`); w.Code != http.StatusForbidden {
		t.Fatalf("otra web marcó la versión: %d", w.Code)
	}
	if w = marcar("http://localhost:8080", `{"version":9}`); w.Code != http.StatusBadRequest {
		t.Fatalf("marcó una versión que no existe: %d", w.Code)
	}
	if w = marcar("http://localhost:8080", `{"version":2}`); w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Set-Cookie"), e.seen(t, "2").String()) {
		t.Fatalf("la isla no pudo marcar la versión pintada: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}

	// Troncos y marcadores: con solo `principal` se ofrece crear el primero; los marcadores van con su motivo.
	w = e.get(t, "/equipo/jig/troncos")
	b = w.Body.String()
	for _, want := range []string{"principal", "verde-completo", "Crear marcador", "Crear un tronco"} {
		if w.Code != 200 || !strings.Contains(b, want) {
			t.Fatalf("troncos: falta %q (código %d)", want, w.Code)
		}
	}
	if w = e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"produccion"}, "tipo": {"moving"}, "cambio": {"3"}, "motivo": {"a producción"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear marcador móvil: %d %s", w.Code, w.Body.String())
	}
	if w = e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"produccion"}, "tipo": {"moving"}, "cambio": {"3"}, "motivo": {"a producción"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "ya se usó") {
		t.Fatalf("un nombre repetido lo rechaza jig y se dice: %d", w.Code)
	}
	if w = e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"verde"}, "tipo": {"fixed"}, "cambio": {"3"}, "motivo": {"mío"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "servidor de jig") {
		t.Fatalf("un reservado se rechaza: %d", w.Code)
	}
	e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"v9"}, "tipo": {"fixed"}, "cambio": {"2"}, "motivo": {"entrega"}})
	if w = e.postForm(t, "/equipo/jig/marcadores/mover", url.Values{"nombre": {"produccion"}, "cambio": {"2"}, "motivo": {"vuelta atrás"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("mover un móvil: %d", w.Code)
	}
	if w = e.postForm(t, "/equipo/jig/marcadores/mover", url.Values{"nombre": {"v9"}, "cambio": {"3"}, "motivo": {"probar"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "no se mueve") {
		t.Fatalf("un fijo no se mueve: %d", w.Code)
	}
	if w = e.postForm(t, "/equipo/jig/marcadores/borrar", url.Values{"nombre": {"v9"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"v9"}, "tipo": {"fixed"}, "cambio": {"2"}, "motivo": {"entrega"}})
	if b := e.get(t, "/equipo/jig/troncos").Body.String(); !strings.Contains(b, "@produccion") || !strings.Contains(b, "@v9") {
		t.Fatal("los marcadores creados no salen en la tabla")
	}
	if w = e.get(t, "/equipo/jig/selector-tronco?ruta=src"); w.Code != 200 || !strings.Contains(w.Body.String(), "sel-tronco") || !strings.Contains(w.Body.String(), "@verde") {
		t.Fatalf("selector: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(e.get(t, "/equipo/jig/arbol/src").Body.String(), "selector-tronco") {
		t.Fatal("la vista de código no lleva el selector")
	}
	if !strings.Contains(e.get(t, "/equipo/jig/tronco").Body.String(), "selector-tronco") {
		t.Fatal("el tronco no lleva el selector")
	}

	// Versiones: lista vacía, formulario, borrador, página, editar, publicar sin archivos y borrar.
	w = e.get(t, "/equipo/jig/versiones")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Todavía no hay versiones") {
		t.Fatalf("versiones: %d", w.Code)
	}
	// Las notas vienen ya escritas y marcadas como borrador de jighub; mirar el formulario no guarda nada.
	if w = e.get(t, "/equipo/jig/versiones/nueva"); w.Code != 200 || !strings.Contains(w.Body.String(), "Guardar borrador") ||
		!strings.Contains(w.Body.String(), "## Qué trae") || !strings.Contains(w.Body.String(), `name="notas_auto"`) {
		t.Fatalf("formulario de versión: %d", w.Code)
	}
	if !strings.Contains(e.get(t, "/equipo/jig/versiones").Body.String(), "Todavía no hay versiones") {
		t.Fatal("abrir el formulario no crea nada")
	}
	// El número de la primera versión llega escrito en el campo, con su porqué.
	expect(t, e.get(t, "/equipo/jig/versiones/nueva"), 200, `value="v0.1.0"`, `name="etiqueta_auto"`, "primera versión")
	// El borrador sin tocar con otro @N se vuelve a escribir antes de guardar nada.
	auto := "## Qué trae\n\n- de otro cambio\n"
	sum := sha256.Sum256([]byte(strings.TrimSpace(auto))) // como textHash
	if w = e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.0"}, "cambio": {"2"}, "accion": {"publicar"}, "notas": {auto},
		"notas_auto": {hex.EncodeToString(sum[:12])}, "cambio_auto": {"3"}}); w.Code != 200 || !strings.Contains(w.Body.String(), "se volvieron a escribir") || strings.Contains(w.Body.String(), "de otro cambio") {
		t.Fatalf("cambio de @N: %d", w.Code)
	}
	// Ajustes de las notas.
	if w = e.postForm(t, "/equipo/jig/ajustes/notas-de-version", url.Values{"secciones": {"Otros = bug"}}); w.Code != 422 || !strings.Contains(w.Body.String(), "Otros = bug") {
		t.Fatalf("ajuste rechazado: %d", w.Code)
	}
	if w = e.postForm(t, "/equipo/jig/ajustes/notas-de-version", url.Values{"secciones": {"Arreglos = bug"}, "fuera": {"interno"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar ajustes: %d %s", w.Code, w.Body.String())
	}
	expect(t, e.get(t, "/equipo/jig/ajustes/notas-de-version"), 200, "Arreglos = bug", `value="interno"`)
	w = e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "titulo": {"Primera"}, "notas": {"Notas **a mano**."}, "cambio": {"2"}, "accion": {"borrador"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/versiones/v0.1" {
		t.Fatalf("crear borrador: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
	w = e.get(t, "/equipo/jig/versiones/v0.1")
	b = w.Body.String()
	for _, want := range []string{"Primera", "borrador", "<strong>a mano</strong>", "Publicar", "Qué cambió"} {
		if w.Code != 200 || !strings.Contains(b, want) {
			t.Fatalf("versión: falta %q (código %d)", want, w.Code)
		}
	}
	if w = e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"verde"}, "cambio": {"2"}, "accion": {"publicar"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("un nombre reservado se rechaza: %d", w.Code)
	}
	if w = e.postForm(t, "/equipo/jig/versiones/v0.1/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar borrador: %d", w.Code)
	}
	if w = e.get(t, "/equipo/jig/versiones/v0.1"); w.Code != 404 {
		t.Fatalf("el borrador borrado ya no está: %d", w.Code)
	}
}
