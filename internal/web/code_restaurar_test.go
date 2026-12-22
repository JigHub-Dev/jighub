package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Restaurar un archivo como estaba en un @N (code_restaurar.go): el GET no escribe nada y guardar es una edición corriente.

func TestRestaurarDejaElArchivoComoEstaba(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)

	expect(t, e.get(t, "/equipo/jig/restaurar/a.go?de=1"), 200, "Restaurar a.go", `name="base" value="2"`, `name="hash" value="`+h2+`"`,
		`name="ruta_orig" value="a.go"`, "Restaurar a.go como estaba en @1", "-func B() {}", "+func A() {}", "Guardar en el tronco")
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Fatalf("abrir la restauración no debe llamar a land: %d", n)
	}

	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", edA1, "Restaurar a.go como estaba en @1")), "/equipo/jig/cambio/3")
	if got, _ := toy.file(3, "a.go"); got != edA1 {
		t.Errorf("a.go en @3: %q", got)
	}
	// Ya es el texto de la punta: no hay nada que restaurar.
	expect(t, e.get(t, "/equipo/jig/restaurar/a.go?de=1"), 409, "Ya está como en @1")
}

func TestRestaurarUnArchivoBorrado(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("luis", "borra a.go", "a.go", "", true)

	expect(t, e.get(t, "/equipo/jig/restaurar/a.go?de=1"), 200, "Restaurar a.go", `name="base" value="3"`, `name="hash" value=""`, `name="ruta_orig" value=""`)
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 3, "", "", "a.go", edA1, "vuelve a.go")), "/equipo/jig/cambio/4")
	if got, ok := toy.file(4, "a.go"); !ok || got != edA1 {
		t.Errorf("a.go en @4: %q %v", got, ok)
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
		{"/equipo/jig/restaurar/logo.png?de=1", 422, "no se puede restaurar desde la web"},
		{"/equipo/jig/restaurar/.jig/x?de=1", 404, ""},
	} {
		w := e.get(t, c.url)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d (se esperaba %d con %q)", c.url, w.Code, c.code, c.want)
		}
	}
	edNoCambio(t, toy, 2)
}

// La historia y la vista de un @N antiguo ofrecen restaurar solo a quien puede proponer; sin sesión, la dirección pide entrar.
func TestRestaurarEnlacesYPermisos(t *testing.T) {
	e, _ := newEdEnv(t)
	mustContain(t, "historia", body(e.get(t, "/equipo/jig/historia/a.go")), `/equipo/jig/restaurar/a.go?de=1`)
	mustContain(t, "archivo antiguo", body(e.get(t, "/equipo/jig/archivo/@1/a.go")), `/equipo/jig/restaurar/a.go?de=1`)
	notContain(t, "la versión de la punta", body(e.get(t, "/equipo/jig/historia/a.go")), `/equipo/jig/restaurar/a.go?de=2`)

	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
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
