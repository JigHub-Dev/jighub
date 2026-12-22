package web_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// trozo devuelve lo que va desde `desde` hasta el siguiente `hasta`, o nada si no está.
func trozo(b, desde, hasta string) string {
	_, resto, ok := strings.Cut(b, desde)
	if !ok {
		return ""
	}
	dentro, _, _ := strings.Cut(resto, hasta)
	return dentro
}

// La galería en la nube sin sesión: «/» es la portada, así que ni las pestañas ni la paginación pueden apuntar ahí.
func TestGaleriaNoMandaALaPortada(t *testing.T) {
	e := newCloudEnv(t)
	seedGaleria(t, e)
	ctx := context.Background()
	equipo, _ := e.q.GetOrgBySlug(ctx, "equipo")
	for i := range 26 {
		slug := fmt.Sprintf("muestra-%02d", i)
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: equipo.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET listed = true WHERE slug LIKE 'muestra-%'`); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	e.login(t)

	nuevos := expect(t, anon.get(t, "/?orden=nuevos"), 200)
	if orden := trozo(nuevos, `class="gal-orden"`, "</nav>"); !strings.Contains(orden, `href="/?orden=movimiento"`) {
		t.Errorf("desde «Nuevos», «En movimiento» no cambia de orden: %s", orden)
	}
	segunda := expect(t, anon.get(t, "/?orden=movimiento&pagina=2"), 200)
	if paginas := trozo(segunda, `class="mas-viejos"`, "</nav>"); !strings.Contains(paginas, `href="/?orden=movimiento"`) {
		t.Errorf("«Anteriores» desde la segunda página: %s", paginas)
	}
	pasada := expect(t, anon.get(t, "/?orden=movimiento&pagina=9"), 200, "Esta página queda después de la última.", "Ir a la primera página")
	if strings.Contains(pasada, "Todavía no hay proyectos aquí") {
		t.Error("una página pasada de la última no es una galería vacía")
	}
	buscada := expect(t, anon.get(t, "/?q=muestra&pagina=9"), 200, "Esta página queda después de la última.", `href="/?pagina=1&amp;q=muestra"`)
	if strings.Contains(buscada, "Ningún proyecto con") {
		t.Error("la búsqueda sí tiene resultados: es la página la que no existe")
	}
}

func TestGaleriaConSesionCambiaDeOrden(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.login(t)
	b := expect(t, e.get(t, "/?orden=nuevos"), 200)
	if orden := trozo(b, `class="gal-orden"`, "</nav>"); !strings.Contains(orden, `href="/"`) {
		t.Errorf("desde «Nuevos», «En movimiento» vuelve a «/»: %s", orden)
	}
}

// Los formularios que responden 422 van sin hx-boost: con él, htmx no pinta la respuesta y el motivo no se ve.
func TestElPerfilEnseñaPorQueNoSeGuardo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/ajustes/perfil"), 200, `action="/ajustes/perfil" hx-boost="false" data-conserva`)
	expect(t, e.get(t, "/orgs/equipo/presentacion"), 200, `action="/orgs/equipo/presentacion" hx-boost="false" data-conserva`)
	expect(t, e.get(t, "/ajustes/perfil/diseno"), 200, `class="disenar-controles" hx-boost="false" data-conserva`)
}

func TestTextosDeSeguirYDeAparecerEnElInicio(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.login(t)
	expect(t, e.cpost(t, "/orgs/equipo/seguir", url.Values{}), 303)
	expect(t, e.get(t, "/equipo"), 200, `aria-label="Siguiendo, dejar de seguir"`)
	b := expect(t, e.get(t, "/equipo/jig/ajustes/presentacion"), 200, "Aparecer en el inicio", "Buscar encuentra los proyectos públicos aunque no lo marques.")
	if strings.Contains(b, "búsqueda global") {
		t.Error("la casilla no decide si un proyecto público sale al buscar")
	}
}
