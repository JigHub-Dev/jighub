package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"jighub/internal/config"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Toda persona tiene dónde crear a su nombre sin pasar por Organizaciones: también la primera cuenta de la instalación, que
// no se dio de alta ella misma. Lo que publica ahí se ve sin cuenta y lo privado sigue privado.
func TestProyectosASuNombre(t *testing.T) {
	e := newDeviceEnvAt(t, "", func(c *config.Config) { c.OpenOrgs = true })
	e.withOnboarding(t)
	ctx := rls.Maintenance(context.Background(), "prueba: espacios")
	cuenta := func(handle string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	personales := func(handle string) int {
		return e.cuenta(t, `SELECT count(*) FROM org_origins g JOIN users u ON u.id = g.created_by WHERE g.personal AND u.handle = $1`, handle)
	}

	// La primera cuenta: administra, ya es dueña de una organización y no tiene espacio.
	nuria := cuenta("nuria")
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE id = $1`, nuria.ID)
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: equipo.ID, UserID: nuria.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	// Una que nació antes, y otra cuyo nombre ya es el de una organización suya: esa no se convierte.
	cuenta("vieja")
	acme := cuenta("acme")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: e.acme.ID, UserID: acme.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.srv.Bootstrap(ctx)
	e.srv.Bootstrap(ctx)
	for handle, n := range map[string]int{"nuria": 1, "vieja": 1, "acme": 0} {
		if got := personales(handle); got != n {
			t.Errorf("espacios personales de %s: %d, quería %d", handle, got, n)
		}
	}

	// La que llega después lo recibe al ir a crear, sin pasar por /orgs.
	nueva := cuenta("nueva")
	e.sessionFor(t, acme.ID)
	otra := e.cookie
	for _, u := range []store.User{nuria, nueva} {
		e.sessionFor(t, u.ID)
		page := expect(t, e.get(t, "/nuevo"), 200, "Dueño", u.Handle+" (tú)")
		first := regexp.MustCompile(`(?s)id="n-org".*?<option value="([^"]+)"( selected)?`).FindStringSubmatch(page)
		if first == nil || first[1] != u.Handle || first[2] == "" {
			t.Errorf("%s: el primer dueño y el elegido es el propio: %q", u.Handle, first)
		}
		crear := func(name, vis string) {
			w := e.cpost(t, "/nuevo", url.Values{"org": {u.Handle}, "nombre": {name}, "visibilidad": {vis}})
			if w.Code != http.StatusSeeOther {
				t.Fatalf("%s crea %s (%s): %d %s", u.Handle, name, vis, w.Code, regexp.MustCompile(`(?s)class="flash[^"]*".{0,500}`).FindString(body(w)))
			}
		}
		crear("reservado-"+u.Handle, "private")
		if n := e.cuenta(t, `SELECT count(*) FROM organizations WHERE slug = $1 AND private`, u.Handle); n != 1 {
			t.Errorf("%s: crear en privado no abre el espacio", u.Handle)
		}
		// Si lo público no llega a crearse, el espacio sigue como estaba.
		e.cpost(t, "/nuevo", url.Values{"org": {u.Handle}, "nombre": {"reservado-" + u.Handle}, "visibilidad": {"public"}})
		if n := e.cuenta(t, `SELECT count(*) FROM organizations WHERE slug = $1 AND private`, u.Handle); n != 1 {
			t.Errorf("%s: un nombre repetido no abre el espacio", u.Handle)
		}
		crear("abierto-"+u.Handle, "public")
		e.cookie = nil
		if w := e.get(t, "/"+u.Handle+"/abierto-"+u.Handle+"/"); w.Code != http.StatusOK {
			t.Errorf("lo público de %s sin cuenta: %d %s", u.Handle, w.Code, w.Header().Get("Location"))
		}
		if w := e.get(t, "/"+u.Handle+"/reservado-"+u.Handle+"/"); w.Code == http.StatusOK {
			t.Errorf("lo privado de %s se ve sin cuenta", u.Handle)
		}
		if w := e.get(t, "/"+u.Handle); w.Code != http.StatusFound || w.Header().Get("Location") != "/u/"+u.Handle {
			t.Errorf("la página del espacio lleva al perfil: %d %q", w.Code, w.Header().Get("Location"))
		}
		expect(t, e.get(t, "/u/"+u.Handle+"?pestana=proyectos"), 200, "abierto-"+u.Handle)

		// Otra cuenta no ve lo privado, ni puede crear en un espacio ajeno.
		e.cookie = otra
		if w := e.get(t, "/"+u.Handle+"/reservado-"+u.Handle+"/"); w.Code != http.StatusNotFound {
			t.Errorf("lo privado de %s visto por otra cuenta: %d", u.Handle, w.Code)
		}
		if w := e.cpost(t, "/nuevo", url.Values{"org": {u.Handle}, "nombre": {"ajeno-" + u.Handle}, "visibilidad": {"public"}}); e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = $1`, "ajeno-"+u.Handle) != 0 {
			t.Errorf("otra cuenta creó en el espacio de %s: %d", u.Handle, w.Code)
		}
	}
}
