package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Restaurar un archivo tal cual estaba en un @N (code_restaurar.go): el GET enseña lo que cambia y no escribe nada; confirmar
// entra la versión vieja byte a byte, con las mismas comprobaciones que aplicar una sugerencia o revertir.

const restaurarA = "/equipo/jig/restaurar/a.go"

// restForm es la confirmación tal como la manda la página: de es el @N y visto, cómo estaba el archivo al pintarla.
func restForm(de int, visto, motivo string) url.Values {
	return url.Values{"de": {strconv.Itoa(de)}, "visto": {visto}, "motivo": {motivo}}
}

func TestRestaurarDejaElArchivoComoEstaba(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)

	b := expect(t, e.get(t, restaurarA+"?de=1"), 200, "Restaurar a.go", `name="de" value="@1"`, `name="visto" value="`+h2+`"`,
		"Restaurar a.go como estaba en @1", "Cambios contra @2", "-func B() {}", "+func A() {}", "Restaurar en el tronco")
	if strings.Contains(b, `name="contenido"`) {
		t.Error("restaurar no abre un editor")
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Fatalf("abrir la restauración no debe llamar a land: %d", n)
	}

	edRedirect(t, e.postForm(t, restaurarA, restForm(1, h2, "Restaurar a.go como estaba en @1")), "/equipo/jig/cambio/3")
	if got, _ := toy.file(3, "a.go"); got != edA1 {
		t.Errorf("a.go en @3: %q", got)
	}
	if toy.landArg(0, "base") != "@2" || toy.landArg(0, "if_unchanged_since") != "@2" {
		t.Errorf("base del land: %q, condición %q", toy.landArg(0, "base"), toy.landArg(0, "if_unchanged_since"))
	}
	if toy.landArg(0, "agent") != "ana" || toy.landArg(0, "task") != "Restaurar a.go desde la web" {
		t.Errorf("quién y qué: %q %q", toy.landArg(0, "agent"), toy.landArg(0, "task"))
	}
	// Ya es el archivo de la punta: no hay nada que restaurar.
	expect(t, e.get(t, restaurarA+"?de=1"), 409, "Ya está como en @1")
}

// La versión vieja entra byte a byte: ni se cambian los saltos de línea ni se pierde el permiso de ejecución.
func TestRestaurarEsByteAByte(t *testing.T) {
	e, toy := newEdEnv(t)
	viejo := "#!/bin/sh\r\necho uno\n"
	toy.poner(map[string]string{"run.sh": viejo})         // @3
	toy.poner(map[string]string{"run.sh": "#!/bin/sh\n"}) // @4
	toy.marcar("run.sh", "")

	expect(t, e.postForm(t, "/equipo/jig/restaurar/run.sh", restForm(3, edHash("#!/bin/sh\n")+"+x", "vuelve run.sh")), http.StatusSeeOther)
	if got, _ := toy.file(5, "run.sh"); got != viejo {
		t.Errorf("run.sh en @5: %q", got)
	}
	toy.mu.Lock()
	defer toy.mu.Unlock()
	files, _ := toy.sent[0]["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["executable"] != true {
		t.Errorf("sin el permiso de ejecución: %v", files)
	}
}

func TestRestaurarUnArchivoBorrado(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("luis", "borra a.go", "a.go", "", true)

	expect(t, e.get(t, restaurarA+"?de=1"), 200, "Restaurar a.go", "El archivo se vuelve a crear", `name="visto" value=""`)
	edRedirect(t, e.postForm(t, restaurarA, restForm(1, "", "vuelve a.go")), "/equipo/jig/cambio/4")
	if got, ok := toy.file(4, "a.go"); !ok || got != edA1 {
		t.Errorf("a.go en @4: %q %v", got, ok)
	}
}

// Si el archivo cambió después de ver la página, no se escribe nada; tampoco si cambia mientras entra.
func TestRestaurarNoPisaLoQueEntroEntretanto(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)
	bea := "package a\n\nfunc A() { z() }\n"
	toy.externo("bea", "lo de bea", "a.go", bea, false) // @3

	expect(t, e.postForm(t, restaurarA, restForm(1, h2, "vuelve")), http.StatusConflict, "El archivo cambió en el tronco", `name="visto" value="`+edHash(bea)+`"`)
	edNoCambio(t, toy, 3)
	if n := toy.lands(); n != 0 {
		t.Fatalf("no debe llegar a jig: %d land", n)
	}

	carla := "package a\n\nfunc A() { w() }\n"
	toy.alAunir(func() { toy.cambio("carla", "lo de carla", "a.go", carla, false) })
	expect(t, e.postForm(t, restaurarA, restForm(1, edHash(bea), "vuelve")), http.StatusConflict, "mientras confirmabas")
	if got, _ := toy.file(toy.tipN(), "a.go"); got != carla {
		t.Errorf("el cambio de carla debe quedar intacto: %q", got)
	}
}

func TestRestaurarZonaProtegidaRetiene(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.retener()
	expect(t, e.postForm(t, restaurarA, restForm(1, edHash(edA2), "vuelve")), 200, "El cambio espera una aprobación", "(A1)", "zona protegida")
	edNoCambio(t, toy, 2)
}

// Restaurar una versión que llevaba una clave la retiene, como cualquier otra entrada desde jighub.
func TestRestaurarNoMeteUnaClaveRetenida(t *testing.T) {
	e, toy := newEdEnv(t)
	clave := "package a\n\nconst k = \"" + "AKIA" + "Q7RXM2PL9KD4WZTN" + "\"\n"
	toy.poner(map[string]string{"a.go": clave}) // @3
	toy.poner(map[string]string{"a.go": edA2})  // @4
	if w := e.post(t, "/equipo/jig/claves/ajustes", url.Values{"retener": {"on"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("retener claves: %d", w.Code)
	}
	w := e.postForm(t, restaurarA, restForm(3, edHash(edA2), "vuelve a la clave"))
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("con una clave retenida: %d %.600s", w.Code, body(w))
	}
	edNoCambio(t, toy, 4)
	if n := toy.lands(); n != 0 {
		t.Errorf("la clave no debe llegar a jig: %d land", n)
	}
}

// Quien no puede entrar cambios confirma y queda como propuesta: el tronco no se toca.
func TestRestaurarSinPermisoPropone(t *testing.T) {
	e, toy := newEdEnv(t)
	hacerPublico(t, e)
	fuera := e.addUser(t, "fuera", "", false)
	e.sessionFor(t, fuera.ID)

	expect(t, e.get(t, restaurarA+"?de=1"), 200, "Proponer la restauración", "Título de la propuesta")
	edRedirect(t, e.postForm(t, restaurarA, restForm(1, edHash(edA2), "vuelve a.go")), "/equipo/jig/propuestas/1")
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("una propuesta no debe llamar a land: %d", n)
	}
}

func TestRestaurarRechaza(t *testing.T) {
	e, toy := newEdEnv(t)
	for _, c := range []struct {
		url  string
		code int
		want string
	}{
		{"/equipo/jig/restaurar/a.go", 400, "Ese @N no vale"},
		{"/equipo/jig/restaurar/a.go?de=x", 400, "Ese @N no vale"},
		{"/equipo/jig/restaurar/a.go?de=2", 409, "Ya está como en @2"},
		{"/equipo/jig/restaurar/a.go?de=9", 404, "todavía no existe"},
		{"/equipo/jig/restaurar/nada.go?de=1", 404, "no existe en @1"},
		{"/equipo/jig/restaurar/logo.png?de=1", 409, "Ya está como en @1"},
		{"/equipo/jig/restaurar/.jig/x?de=1", 404, ""},
	} {
		w := e.get(t, c.url)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d (se esperaba %d con %q)", c.url, w.Code, c.code, c.want)
		}
	}
	edNoCambio(t, toy, 2)
}

// Un binario también vuelve: sin diff, con lo que pesa, y entra byte a byte.
func TestRestaurarUnBinario(t *testing.T) {
	e, toy := newEdEnv(t)
	antes, _ := toy.file(1, "logo.png")
	toy.poner(map[string]string{"logo.png": "\x00otra cosa"}) // @3
	const url = "/equipo/jig/restaurar/logo.png"
	b := expect(t, e.get(t, url+"?de=1"), 200, "no se enseñan las diferencias", `name="visto"`)
	m := regexp.MustCompile(`name="visto" value="([^"]*)"`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("falta la huella de lo visto")
	}
	edRedirect(t, e.postForm(t, url, restForm(1, m[1], "vuelve el logo")), "/equipo/jig/cambio/4")
	if got, _ := toy.file(4, "logo.png"); got != antes {
		t.Errorf("logo en @4: %q", got)
	}
}

func hacerPublico(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
}

// La historia y la vista de un @N antiguo ofrecen restaurar solo a quien puede proponer; sin sesión, la dirección pide entrar.
func TestRestaurarEnlacesYPermisos(t *testing.T) {
	e, _ := newEdEnv(t)
	mustContain(t, "historia", body(e.get(t, "/equipo/jig/historia/a.go")), `/equipo/jig/restaurar/a.go?de=1`)
	mustContain(t, "archivo antiguo", body(e.get(t, "/equipo/jig/archivo/@1/a.go")), `/equipo/jig/restaurar/a.go?de=1`)
	notContain(t, "la versión de la punta", body(e.get(t, "/equipo/jig/historia/a.go")), `/equipo/jig/restaurar/a.go?de=2`)

	hacerPublico(t, e)
	for _, u := range []string{"/equipo/jig/historia/a.go", "/equipo/jig/archivo/@1/a.go"} {
		notContain(t, "sin sesión "+u, e.anon(t, u).Body.String(), "/restaurar/")
	}
	w := e.anon(t, "/equipo/jig/restaurar/a.go?de=1")
	if w.Code == 200 || strings.Contains(w.Body.String(), "func A()") {
		t.Errorf("sin sesión no se abre la restauración: %d", w.Code)
	}
}

// La historia de un archivo deja marcar dos versiones y compararlas; una carpeta o un archivo con una sola versión, no.
func TestHistoriaDejaElegirDosVersiones(t *testing.T) {
	e, _ := newEdEnv(t)
	mustContain(t, "historia", body(e.get(t, "/equipo/jig/historia/a.go")), `id="hist-comparar"`, `action="/equipo/jig/comparar"`,
		`name="de" value="@1" checked`, `name="a" value="@2" checked`)
	for _, u := range []string{"/equipo/jig/historia/README.md", "/equipo/jig/historia"} {
		notContain(t, u, body(e.get(t, u)), "hist-comparar")
	}
	w := e.get(t, "/equipo/jig/comparar?ruta=a.go&de=%401&a=%402")
	if w.Code != 303 || w.Header().Get("Location") != "/equipo/jig/comparar/@1..@2?ruta=a.go" {
		t.Errorf("lo que manda el formulario: %d %q", w.Code, w.Header().Get("Location"))
	}
}

// Si jig frena la restauración por quitar casi todo lo de ahora, pide marcarlo; nada se confirma solo.
func TestRestaurarPisadaPideConfirmar(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.clobber = true
	form := restForm(1, edHash(edA2), "vuelve a.go")
	expect(t, e.postForm(t, restaurarA, form), http.StatusConflict, `name="reemplazar" value="a.go"`)
	edNoCambio(t, toy, 2)
	form.Set("reemplazar", "a.go")
	edRedirect(t, e.postForm(t, restaurarA, form), "/equipo/jig/cambio/3")
}
