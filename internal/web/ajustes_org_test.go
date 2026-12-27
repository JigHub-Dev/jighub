package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Los ajustes de organización repartidos en secciones: cada quien ve las mismas páginas que antes, y la visibilidad,
// que ahora tiene la suya, la cambian los mismos.
func TestLosAjustesDeOrganizacionRepartidos(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña de la organización
	ctx := t.Context()
	owner := e.cookie
	org := mustOrg(t, e)
	person := func(handle string, role string) *http.Cookie {
		t.Helper()
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		e.sessionFor(t, u.ID)
		return e.cookie
	}
	maintainer, member, outsider := person("marta", "maintainer"), person("beto", "contributor"), person("fran", "")
	const base = "/orgs/equipo"

	// Lo que solo es del dueño no aparece ni en el menú ni en el buscador de los demás.
	soloDueno := []string{"/presentacion", "/visibilidad", "/borrar", "/nombre", "/webhooks", "/seguridad", "/externos", "/roles"}
	for _, who := range []*http.Cookie{maintainer, member} {
		e.cookie = who
		for _, page := range []string{"/proyectos", "/miembros", "/equipos", "/agentes", "/ajustes/buscar?q=borrar", "/ajustes/buscar?q=visibilidad"} {
			b := expect(t, e.get(t, base+page), http.StatusOK)
			for _, p := range soloDueno {
				if strings.Contains(b, `href="`+base+p) {
					t.Errorf("en %s se ofrece %s a quien no dirige", page, p)
				}
			}
		}
		expect(t, e.get(t, base+"/visibilidad"), http.StatusForbidden)
	}
	e.cookie = owner
	expect(t, e.get(t, base+"/miembros"), http.StatusOK, `href="`+base+`/visibilidad"`, `href="`+base+`/roles"`)
	expect(t, e.get(t, base+"/ajustes/buscar?q=visibilidad"), http.StatusOK, `href="`+base+`/visibilidad`)
	expect(t, e.get(t, base+"/visibilidad"), http.StatusOK, `id="ov-t"`, `name="visibilidad"`)
	if strings.Contains(body(e.get(t, base+"/presentacion")), `name="visibilidad"`) {
		t.Error("la visibilidad sigue en la presentación")
	}

	private := func() bool {
		t.Helper()
		o, err := e.q.GetOrg(ctx, org.ID)
		if err != nil {
			t.Fatal(err)
		}
		return o.Private
	}
	was, other := private(), "privada"
	if was {
		other = "publica"
	}
	for _, who := range []*http.Cookie{maintainer, member, outsider, nil} {
		e.cookie = who
		e.cpost(t, base+"/visibilidad", url.Values{"visibilidad": {other}})
		if private() != was {
			t.Fatal("cambió quién ve la organización sin ser dueño")
		}
	}
	for _, who := range []*http.Cookie{outsider, nil} {
		e.cookie = who
		if w := e.get(t, base+"/visibilidad"); w.Code == http.StatusOK {
			t.Errorf("de fuera se ve la página de visibilidad")
		}
	}
}
