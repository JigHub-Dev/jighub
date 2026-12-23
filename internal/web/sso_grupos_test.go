package web_test

import (
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/auth"
)

// Un grupo llega en el id_token y da rol, pero la verificación en dos pasos y las reglas las sigue poniendo solo la dueña.
func TestSSOGruposPorLaPantalla(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	form := url.Values{"grupo": {"dev"}, "rol_grupo": {"owner"}}
	e.do(t, http.MethodPost, "/orgs/equipo/seguridad/sso/grupos", form, e.cookie)
	if n := e.count(t, `SELECT count(*) FROM sso_group_rules`); n != 0 {
		t.Fatalf("aceptó el rol de dueño: %d", n)
	}
	form.Set("rol_grupo", "maintainer")
	e.do(t, http.MethodPost, "/orgs/equipo/seguridad/sso/grupos", form, e.cookie)
	if n := e.count(t, `SELECT count(*) FROM sso_group_rules WHERE group_value = 'dev' AND role = 'maintainer'`); n != 1 {
		t.Fatalf("regla: %d", n)
	}

	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	e.idp.Claims["groups"] = []string{"dev"}
	ses := cookieOf(e.flow(t, "/sso/"+ssoRef+"/entrar"), auth.CookieName)
	if ses == nil {
		t.Fatal("no entró")
	}
	nora := mustUser(t, e.env, "nora")
	if n := e.count(t, `SELECT count(*) FROM org_members WHERE user_id = $1 AND role = 'maintainer'`, nora.ID); n != 1 {
		t.Fatalf("rol por grupo: %d", n)
	}
	e.do(t, http.MethodPost, "/orgs/equipo/seguridad/sso/grupos", url.Values{"grupo": {"otro"}, "rol_grupo": {"reader"}}, ses)
	if n := e.count(t, `SELECT count(*) FROM sso_group_rules`); n != 1 {
		t.Errorf("quien no es dueña añadió una regla: %d", n)
	}
}
