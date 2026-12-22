package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Claves de mentira del archivo claves.go del jigd de juguete (code_pages_test.go).
const (
	tokenDeMentira = "Q7f9Kp2LmZ4xRt8VbN3cHj6WsD1aYg5eU0"
	pemDeMentira   = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIB"
)

func TestCitaDeLineas(t *testing.T) {
	e := newCodeEnv(t)
	w := e.get(t, "/equipo/jig/lineas/@3/a.go?l=3-4")
	b := expect(t, w, http.StatusOK, `class="cita-codigo"`, "líneas 3 a 4", "hl-", `href="/equipo/jig/archivo/@3/a.go#L3-L4"`)
	if strings.Count(b, `class="cita-f"`) != 2 || strings.Contains(b, "package") || strings.Contains(b, "<html") {
		t.Errorf("solo las líneas pedidas y sin la página:\n%s", b)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("la cita no se guarda: %q", cc)
	}
	// al revés y más allá del final
	expect(t, e.get(t, "/equipo/jig/lineas/@3/a.go?l=9-4"), http.StatusOK, "línea 4")

	for _, p := range []string{
		"/equipo/jig/lineas/a.go?l=1", "/equipo/jig/lineas/@3/a.go", "/equipo/jig/lineas/@3/a.go?l=0", "/equipo/jig/lineas/@3/a.go?l=9",
		"/equipo/jig/lineas/@3/a.go?l=1,2", "/equipo/jig/lineas/@3/no.go?l=1", "/equipo/jig/lineas/@99/a.go?l=1",
	} {
		if w := e.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, quería 404", p, w.Code)
		}
	}
}

func TestCitaDeLineasTieneTope(t *testing.T) {
	e := newCodeEnv(t)
	b := expect(t, e.get(t, "/equipo/jig/lineas/@3/largo.txt?l=1-100"), http.StatusOK, "líneas 1 a 30", "70 líneas más")
	if n := strings.Count(b, `class="cita-f"`); n != 30 {
		t.Errorf("filas: %d", n)
	}
}

func TestCitaDeLineasTapaLasClaves(t *testing.T) {
	e := newCodeEnv(t)
	for _, l := range []string{"1-20", "6", "7-8"} { // también pidiendo solo el cuerpo de la clave, sin la línea BEGIN
		b := expect(t, e.get(t, "/equipo/jig/lineas/@3/claves.go?l="+l), http.StatusOK, "••••••")
		if strings.Contains(b, tokenDeMentira[:12]) || strings.Contains(b, pemDeMentira[:20]) {
			t.Errorf("l=%s enseña una clave:\n%s", l, b)
		}
	}
}

// Quien no puede leer el proyecto se queda con el enlace: la respuesta es la de algo que no existe, sin nombre ni código.
func TestCitaDeLineasPorLector(t *testing.T) {
	e := newCodeEnv(t)
	ctx := context.Background()
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []store.CreateProjectParams{
		{OrgID: ajena.ID, Slug: "zzoculto", Name: "Zzsecreto", JigdProject: "zzoculto", Visibility: "private"},
		{OrgID: mustOrg(t, e).ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"},
	} {
		if _, err := e.q.CreateProject(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	w := e.get(t, "/zzajena/zzoculto/lineas/@3/a.go?l=3")
	if b := body(w); w.Code != http.StatusNotFound || strings.Contains(b, "Zzsecreto") || strings.Contains(b, "x()") || strings.Contains(b, "cita-codigo") {
		t.Errorf("privado ajeno: %d\n%s", w.Code, b)
	}
	if w := e.get(t, "/zzajena/noexiste/lineas/@3/a.go?l=3"); w.Code != http.StatusNotFound {
		t.Errorf("lo que no existe: %d", w.Code)
	}
	expect(t, e.get(t, "/equipo/cerrado/lineas/@3/a.go?l=3"), http.StatusOK, "cita-codigo") // la dueña sí
	w = e.anon(t, "/equipo/cerrado/lineas/@3/a.go?l=3")
	if b := body(w); w.Code != http.StatusNotFound || strings.Contains(b, "x()") || strings.Contains(b, "cita-codigo") {
		t.Errorf("sin sesión en privado: %d\n%s", w.Code, b)
	}
}

// El texto guardado y lo que sale por otras puertas llevan solo el enlace: el código no se copia.
func TestCitaDeLineasNoSeCopiaEnElTexto(t *testing.T) {
	e := newCodeEnv(t)
	enlace := "https://jighub.test/equipo/jig/archivo/@3/a.go#L3"
	w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Mira esta línea"}, "body": {enlace}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %s", w.Code, body(w))
	}
	page := expect(t, e.get(t, w.Header().Get("Location")), http.StatusOK, `href="`+enlace+`"`)
	if strings.Contains(page, "cita-codigo") || strings.Contains(page, "x()") {
		t.Errorf("la página guardada no lleva el código:\n%s", page)
	}
}

func TestAbrirIssueDesdeLineasConservaElEnlace(t *testing.T) {
	e := newCodeEnv(t)
	expect(t, e.get(t, "/equipo/jig/archivo/@3/a.go"), http.StatusOK, "data-copiar-lineas", `data-issue-lineas="/equipo/jig/archivo/@3/a.go"`)
	cuerpo := url.QueryEscape("https://jighub.test/equipo/jig/archivo/@3/a.go#L3")
	// en la elección de plantilla y ya en el formulario
	expect(t, e.get(t, "/equipo/jig/issues/nuevo?cuerpo="+cuerpo), http.StatusOK, "cuerpo="+cuerpo)
	expect(t, e.get(t, "/equipo/jig/issues/nuevo?plantilla=-&cuerpo="+cuerpo), http.StatusOK, "archivo/@3/a.go#L3</textarea>")
}
