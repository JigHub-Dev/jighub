package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// privadoConOtro deja «jig» privado y crea «otro», el proyecto al que sí llega quien no llega a «jig».
func privadoConOtro(t *testing.T, e *env) {
	t.Helper()
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: mustOrg(t, e).ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
}

// conRol es otra cuenta, fuera de la organización, con ese rol en un proyecto de «equipo», y su navegador.
func (e *env) conRol(t *testing.T, handle, slug, role string) (*env, store.User) {
	t.Helper()
	ctx := context.Background()
	other, u := e.account(t, handle, "", "")
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
	return other, u
}

// variosNada comprueba que ninguna ruta de «varios archivos» responde ni enseña nada a quien no llega al proyecto.
func variosNada(t *testing.T, who *env) {
	t.Helper()
	// a.go abierto en @1 y cambiado después: a quien puede, el choque le devolvería la versión de ahora.
	form := variosForm(t, "revisar", map[string]any{"orig": "a.go", "ruta": "a.go", "base": 1, "hash": edHash(edA1), "texto": "package a\n"})
	save := variosForm(t, "guardar", map[string]any{"orig": "", "ruta": "colado.txt", "base": 2, "hash": "", "texto": "hola\n"})
	for _, path := range []string{"/equipo/jig/varios", "/equipo/jig/varios/archivo/a.go"} {
		if w := who.get(t, path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "func B") {
			t.Errorf("GET %s: %d", path, w.Code)
		}
	}
	for _, f := range []url.Values{form, save} {
		if w := who.postForm(t, "/equipo/jig/varios", f); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "func B") {
			t.Errorf("POST %s: %d %.200s", f.Get("accion"), w.Code, w.Body.String())
		}
	}
}

func TestVariosConAccesoAOtroProyectoNiAbreNiGuarda(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	// El control: quien sí llega recibe el archivo.
	expect(t, e.get(t, "/equipo/jig/varios/archivo/a.go"), 200, "func B")

	bea, _ := e.conRol(t, "bea", "otro", "maintainer")
	variosNada(t, bea)
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("no debe llegar nada a jig: %d", n)
	}
}

// La web no atiende tokens: ni el de una persona ni el de un agente abren o guardan.
func TestVariosConTokenNoEntraPorLaWeb(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	tok := e.newToken(t, "todo", "project.read", "project.propose", "project.land")
	e.cookie = nil
	form := variosForm(t, "guardar", map[string]any{"orig": "", "ruta": "colado.txt", "base": 2, "hash": "", "texto": "hola\n"})
	if w := e.post(t, "/equipo/jig/varios", form, map[string]string{"Authorization": "Bearer " + tok}); w.Code == http.StatusOK {
		t.Errorf("con token y sin sesión: %d %.200s", w.Code, w.Body.String())
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("no debe llegar nada a jig: %d", n)
	}
}

func TestVariosQuienSoloLeeProponeYNoEntra(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	luis, _ := e.conRol(t, "luis", "jig", "reader")
	form := variosForm(t, "guardar",
		map[string]any{"orig": "a.go", "ruta": "a.go", "base": 2, "hash": edHash(edA2), "texto": "package a\n"},
		map[string]any{"orig": "", "ruta": "nuevo.txt", "base": 2, "hash": "", "texto": "hola\n"},
	)
	expect(t, luis.postForm(t, "/equipo/jig/varios", form), 200, `"href":"/equipo/jig/propuestas/1"`)
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("quien solo lee no entra nada al tronco: %d", n)
	}
}

// El borrador vive en el navegador: enviarlo después de perder el acceso no guarda ni devuelve nada.
func TestVariosTrasPerderElAccesoElBorradorNoHaceNada(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	cata, u := e.conRol(t, "cata", "jig", "contributor")
	expect(t, cata.get(t, "/equipo/jig/varios"), 200)
	expect(t, cata.get(t, "/equipo/jig/varios/archivo/a.go"), 200, "func B")

	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, u.ID)
	variosNada(t, cata)
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("no debe llegar nada a jig: %d", n)
	}
}

// Pasar de contribuir a solo leer con la página abierta: lo que iba a entrar queda en propuesta.
func TestVariosAlBajarDeRolYaNoEntraAlTronco(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	cata, u := e.conRol(t, "cata", "jig", "contributor")
	expect(t, cata.get(t, "/equipo/jig/varios"), 200)
	e.sql(t, `UPDATE project_roles SET role = 'reader' WHERE user_id = $1`, u.ID)

	form := variosForm(t, "guardar", map[string]any{"orig": "", "ruta": "nuevo.txt", "base": 2, "hash": "", "texto": "hola\n"})
	expect(t, cata.postForm(t, "/equipo/jig/varios", form), 200, `"href":"/equipo/jig/propuestas/1"`)
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("ya no puede entrar al tronco: %d", n)
	}
}

// El acceso se pierde mientras el formulario está llegando.
func TestVariosReleeElPermisoAlRecibirElFormulario(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	cata, _ := e.conRol(t, "cata", "jig", "contributor")
	form := variosForm(t, "guardar", map[string]any{"orig": "", "ruta": "colado.txt", "base": 2, "hash": "", "texto": "hola\n"})
	w := cata.hooked(t, "/equipo/jig/varios", "application/x-www-form-urlencoded", []byte(form.Encode()), `DELETE FROM project_roles`)
	if w.Code != http.StatusNotFound {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("no debe llegar nada a jig: %d", n)
	}
}
