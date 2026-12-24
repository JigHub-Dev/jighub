package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Los filtros de la historia (code_historia_filtro.go). El juguete del editor tiene a.go en @1 y @2 con fechas de
// diciembre de 2026; `externo` añade un cambio de otro agente.

func TestHistoriaFiltradaPorAgenteYFechas(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("zoe", "zoe toca a.go", "a.go", "package a\n", false)

	for _, u := range []string{"/equipo/jig/historia/a.go?agente=zoe", "/equipo/jig/historia?agente=zoe"} {
		b := body(e.get(t, u))
		mustContain(t, u, b, `aria-label="Filtrar la historia"`, "zoe toca a.go", `href="/equipo/jig/cambio/3"`, "Quitar filtros")
		notContain(t, u, b, `href="/equipo/jig/cambio/2"`, `href="/equipo/jig/cambio/1"`)
	}
	// Con filtros, «Qué cambió» es lo que hizo ese @N y no la distancia a la fila de abajo.
	mustContain(t, "qué cambió", body(e.get(t, "/equipo/jig/historia/a.go?agente=zoe")), "/equipo/jig/comparar/@2..@3?ruta=a.go")
	// Una versión vieja que sale sola por el filtro se puede restaurar; la última, no.
	mustContain(t, "restaurar", body(e.get(t, "/equipo/jig/historia/a.go?hasta_dia=2030-01-01")), "/equipo/jig/restaurar/a.go?de=2")
	notContain(t, "la última", body(e.get(t, "/equipo/jig/historia/a.go?agente=zoe")), "/equipo/jig/restaurar/")

	for _, u := range []string{"/equipo/jig/historia/a.go?agente=nadie", "/equipo/jig/historia/a.go?persona=nadie",
		"/equipo/jig/historia/a.go?desde=2030-01-01", "/equipo/jig/historia?hasta_dia=2000-01-01"} {
		b := body(e.get(t, u))
		mustContain(t, u, b, "Ningún cambio con esos filtros")
		notContain(t, u, b, `class="hist-fila"`)
	}
	mustContain(t, "ruta que no existe", body(e.get(t, "/equipo/jig/historia/no/existe?agente=zoe")), "Ningún archivo ni carpeta con esa ruta")

	for _, u := range []string{"/equipo/jig/historia/a.go?desde=ayer", "/equipo/jig/historia/a.go?desde=2026-02-01&hasta_dia=2026-01-01",
		"/equipo/jig/historia/a.go?agente=%00", "/equipo/jig/historia/a.go?persona=" + strings.Repeat("x", 129)} {
		if w := e.get(t, u); w.Code != 400 {
			t.Errorf("%s: %d, se esperaba 400", u, w.Code)
		}
	}
}

// Los filtros no abren nada: en un proyecto privado, quien no puede verlo no recibe ni una fila.
func TestHistoriaFiltradaDeUnPrivado(t *testing.T) {
	e, _ := newEdEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "la dueña", body(e.get(t, "/equipo/jig/historia/a.go?desde=2000-01-01")), `class="hist-fila"`)

	const u = "/equipo/jig/historia/a.go?desde=2000-01-01"
	if w := e.anon(t, u); w.Code == 200 || strings.Contains(w.Body.String(), "hist-fila") {
		t.Errorf("un anónimo lee la historia filtrada de un privado: %d", w.Code)
	}
	ajeno, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ajeno", DisplayName: "Ajeno"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, ajeno.ID)
	if w := e.get(t, u); w.Code == 200 || strings.Contains(w.Body.String(), "hist-fila") {
		t.Errorf("otra cuenta lee la historia filtrada de un privado: %d", w.Code)
	}
}

// jig solo filtra el `log` por archivo: el tronco filtrado por una carpeta sale del índice de rutas.
func TestTroncoFiltradoPorCarpeta(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("zoe", "zoe crea en src", "src/x.go", "package src\n", false)

	b := body(e.get(t, "/equipo/jig/tronco?ruta=src"))
	mustContain(t, "carpeta", b, "zoe crea en src", `href="/equipo/jig/cambio/3"`)
	notContain(t, "carpeta", b, `href="/equipo/jig/cambio/2"`)
}
