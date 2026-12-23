package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Comparar pide sesión y leer los dos lados: lo que no se puede leer contesta igual que lo que no existe.
func TestCompararProyectosPideLeerLosDos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "secreto", Name: "Secreto", JigdProject: "secreto", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/comparar-con"), 200, "Comparar con otro proyecto")

	anon := &env{h: e.h, q: e.q}
	sinSesion := []string{"/equipo/jig/comparar-con?con=equipo/jig", "/equipo/jig/comparar-con/diff.json?con=equipo/jig",
		"/equipo/jig/comparar-con/resumen.json?con=equipo/jig"}
	for _, path := range sinSesion { // jig es privado: para quien no lo ve no existe
		if w := anon.get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("sin sesión, privado, %s: %d", path, w.Code)
		}
	}
	e.visibilidadDeJig(t, "public")
	if w := anon.get(t, "/equipo/jig/comparar-con?con=equipo/jig"); w.Code != http.StatusSeeOther {
		t.Errorf("sin sesión: %d", w.Code)
	}
	if w := anon.get(t, "/equipo/jig/comparar-con/diff.json?con=equipo/jig"); w.Code != http.StatusUnauthorized {
		t.Errorf("sin sesión, JSON: %d", w.Code)
	}
	if w := anon.get(t, "/equipo/jig/comparar-con/resumen.json?con=equipo/jig"); w.Code != http.StatusUnauthorized {
		t.Errorf("sin sesión, resumen: %d", w.Code)
	}
	e.visibilidadDeJig(t, "private")

	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	e.lectorDeJig(t, beto.ID)
	for _, con := range []string{"equipo/secreto", "equipo/no-existe"} {
		for _, path := range []string{"/equipo/jig/comparar-con?con=" + con, "/equipo/jig/comparar-con/diff.json?con=" + con,
			"/equipo/jig/comparar-con/diff.json?archivo=a.go&con=" + con, "/equipo/jig/comparar-con/resumen.json?con=" + con} {
			w := other.get(t, path)
			b := body(w)
			if w.Code != http.StatusNotFound || !strings.Contains(b, "o no lo puedes leer") || strings.Contains(b, " quitados, ") {
				t.Errorf("%s: %d %.300s", path, w.Code, b)
			}
		}
	}
}

// visibilidadDeJig cambia quién ve «jig».
func (e *env) visibilidadDeJig(t *testing.T, v string) {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: v}); err != nil {
		t.Fatal(err)
	}
}

// El diff entre proyectos deja abrir cada archivo como queda en este.
func TestComparaProyectosEnlazaElArchivo(t *testing.T) {
	e, _ := newEdEnv(t)

	b := body(e.get(t, "/equipo/jig/comparar-con?con=equipo/jig&con_en=1"))
	if !strings.Contains(b, `data-ver-archivo="/equipo/jig/archivo/@`) {
		t.Errorf("falta la dirección de «Ver archivo»:\n%.600s", b)
	}
}
