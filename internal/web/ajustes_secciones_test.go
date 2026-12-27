package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Repartir los ajustes en secciones no cambia quién ve ni quién guarda: se prueba con un dueño, un mantenedor, un miembro
// y alguien sin cuenta.
func TestLosAjustesRepartidosNoCambianLosPermisos(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña de la organización
	ctx := t.Context()
	owner := e.cookie
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	person := func(handle, role string) *http.Cookie {
		t.Helper()
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		e.sessionFor(t, u.ID)
		return e.cookie
	}
	maintainer, member := person("marta", "maintainer"), person("beto", "contributor")
	saved := func() (desc, vis string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT description, visibility FROM projects WHERE id = $1`, p.ID).Scan(&desc, &vis); err != nil {
			t.Fatal(err)
		}
		return desc, vis
	}

	const base = "/equipo/jig/ajustes"
	pages := []string{base, base + "/acceso", base + "/presentacion", base + "/avanzado", base + "/reglas", base + "/buscar?q=visibilidad"}
	for _, who := range []*http.Cookie{owner, maintainer} {
		e.cookie = who
		for _, page := range pages {
			expect(t, e.get(t, page), http.StatusOK)
		}
	}
	e.cookie = member
	for _, page := range pages {
		expect(t, e.get(t, page), http.StatusForbidden)
	}
	e.cookie = nil
	for _, page := range pages {
		if w := e.get(t, page); w.Code == http.StatusOK {
			t.Errorf("sin cuenta se ve %s", page)
		}
	}

	// Quién puede leer el proyecto se cambia en Acceso: el mantenedor lo ve sin poder tocarlo, como antes en General.
	e.cookie = owner
	if b := expect(t, e.get(t, base+"/acceso"), http.StatusOK, `id="vis-t"`, `name="visibilidad"`); strings.Contains(b, `<fieldset class="opciones" disabled`) {
		t.Error("a la dueña le sale la visibilidad apagada")
	}
	e.cookie = maintainer
	expect(t, e.get(t, base+"/acceso"), http.StatusOK, `id="vis-t"`, `<fieldset class="opciones" disabled`)
	for _, page := range []string{base, base + "/avanzado"} {
		if strings.Contains(body(e.get(t, page)), `name="visibilidad"`) {
			t.Errorf("la visibilidad sigue en %s", page)
		}
	}

	// La descripción se edita en un solo sitio.
	if strings.Contains(body(e.get(t, base)), `name="descripcion"`) {
		t.Error("General sigue pidiendo la descripción")
	}
	expect(t, e.cpost(t, base+"/presentacion", url.Values{"descripcion": {"La pone quien mantiene"}}), http.StatusSeeOther)
	expect(t, e.cpost(t, base, url.Values{"nombre": {p.Name}, "descripcion": {"por la puerta de atrás"}}), http.StatusSeeOther)
	desc, vis := saved()
	if desc != "La pone quien mantiene" {
		t.Fatalf("descripción tras guardar el nombre: %q", desc)
	}

	// Ni el mantenedor, ni un miembro, ni alguien sin cuenta cambian quién lo lee; un miembro y alguien sin cuenta no guardan nada.
	other := "internal"
	if vis == other {
		other = "private"
	}
	for _, who := range []*http.Cookie{maintainer, member, nil} {
		e.cookie = who
		e.cpost(t, base+"/visibilidad", url.Values{"visibilidad": {other}})
	}
	for _, who := range []*http.Cookie{member, nil} {
		e.cookie = who
		e.cpost(t, base+"/presentacion", url.Values{"descripcion": {"intrusa"}})
		e.cpost(t, base, url.Values{"nombre": {"Otro nombre"}})
	}
	if d, v := saved(); d != desc || v != vis {
		t.Fatalf("cambió sin permiso: %q %q", d, v)
	}
	if now, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"}); err != nil || now.Name != p.Name {
		t.Fatalf("el nombre cambió sin permiso: %q %v", now.Name, err)
	}
	e.cookie = owner
	expect(t, e.cpost(t, base+"/visibilidad", url.Values{"visibilidad": {other}}), http.StatusSeeOther)
	if _, v := saved(); v != other {
		t.Fatalf("la dueña no pudo cambiar la visibilidad: %q", v)
	}
}
