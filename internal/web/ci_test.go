package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Identidad de CI por la web: las dos pantallas, el alta con su formulario (también los errores sin perder lo escrito), la pausa, el
// borrado, la prueba con un token de muestra y los permisos. El intercambio de punta a punta está en internal/tokens/ci_test.go.

func TestIdentidadDeCIPantallas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	proj, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}

	// Vacía: sin políticas, con los ejemplos de GitHub Actions y GitLab CI y el aviso de que falta un agente.
	b := expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Identidad de CI", "Todavía no hay ninguna política", "Hace falta un agente",
		"GitHub Actions", "id-token: write", "ACTIONS_ID_TOKEN_REQUEST_URL", "GitLab CI", "id_tokens:", "JIGHUB_OIDC",
		"urn:ietf:params:oauth:token-type:jwt", "http://localhost:8080/oauth/token", "Probar con un token de muestra", "Todavía no hay actividad")
	if strings.Contains(b, "Crear política") {
		t.Error("sin agentes no se ofrece el formulario")
	}
	expect(t, e.get(t, "/orgs/equipo/identidad-ci"), 200, "Identidad de CI", "Todavía no hay ninguna política")
	expect(t, e.get(t, "/orgs/equipo/agentes"), 200, "/orgs/equipo/identidad-ci")

	// Un agente de Ana con acceso al proyecto.
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"ci-bot"}, "nombre": {"Bot de CI"}, "responsable": {"yo"}}), 303)
	bot, err := e.q.GetUserByHandle(ctx, "ci-bot")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Crear política", "@ci-bot", "Aprobar zonas protegidas y ajustar el proyecto no se pueden dar")

	form := func(mut func(url.Values)) url.Values {
		v := url.Values{"nombre": {"Checks desde main"}, "emisor": {"github"}, "audiencia": {"http://localhost:8080"}, "sub": {"repo:acme/app:ref:refs/heads/main"},
			"agente": {"ci-bot"}, "permiso": {"project.read", "project.land"}, "segundos": {"300"}}
		if mut != nil {
			mut(v)
		}
		return v
	}

	// Un comodín peligroso vuelve a la misma página con lo escrito y el motivo, sin crear nada.
	w := e.cpost(t, "/equipo/jig/ajustes/ci", form(func(v url.Values) { v.Set("sub", "*"); v.Set("nombre", "Mi política") }))
	b = expect(t, w, 400, "aceptaría cualquier token", "Mi política", "http://localhost:8080")
	if strings.Contains(b, "Todavía no hay ninguna política") == false {
		t.Error("no se creó nada")
	}
	// Permisos que una política no puede dar.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci", form(func(v url.Values) { v.Set("permiso", "project.approve") })), 400, "no puede darlo")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci", form(func(v url.Values) { v.Set("segundos", "900") })), 400, "segundos")
	// Lo que el token de CI no sirve para hacer ni se ofrece ni se admite, en el proyecto y en la organización.
	for _, path := range []string{"/equipo/jig/ajustes/ci", "/orgs/equipo/identidad-ci"} {
		page := expect(t, e.get(t, path), 200, `value="project.read"`)
		for _, none := range []string{"project.comment", "project.checks", "project.deploy"} {
			if strings.Contains(page, `value="`+none+`"`) {
				t.Errorf("%s ofrece %s", path, none)
			}
			expect(t, e.cpost(t, path, form(func(v url.Values) { v.Set("permiso", none) })), 400, "no se puede pedir en una política de CI")
		}
	}

	// Alta buena: redirige y la lista la muestra con su agente, sus condiciones y lo que puede.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci", form(nil)), 303)
	b = expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Checks desde main", "GitHub Actions", "@ci-bot", "repo:acme/app:ref:refs/heads/main", "project.land", "Sin usar", "Pausar", "Borrar")
	if strings.Contains(b, "Todavía no hay ninguna política") {
		t.Error("la lista ya no está vacía")
	}
	expect(t, e.get(t, "/orgs/equipo/identidad-ci"), 200, "Checks desde main", "jig")
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Creó una política de identidad de CI")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci", form(nil)), 409, "Ya hay una política")

	// Probar con una muestra: lo que no es un JWT se rechaza sin repetirlo; nunca se guarda ni se gasta.
	muestra := "eyJhbGciOiJFUzI1NiJ9.cuerpo-que-no-es-json.firma"
	w = e.cpost(t, "/equipo/jig/ajustes/ci/probar", url.Values{"token": {muestra}})
	b = expect(t, w, 400, "no parece un token de CI")
	if strings.Contains(b, muestra) {
		t.Error("la página no repite el token de muestra")
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("la prueba no se guarda en caché: %q", cc)
	}
	var n int
	if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM trust_token_uses").Scan(&n); err != nil || n != 0 {
		t.Errorf("probar no gasta jti: %d %v", n, err)
	}

	// Pausar y reactivar; borrar.
	pol, err := e.q.ListTrustPoliciesOfProject(ctx, store.ListTrustPoliciesOfProjectParams{OrgID: org.ID, ProjectID: &proj.ID})
	if err != nil || len(pol) != 1 {
		t.Fatalf("políticas: %v %v", pol, err)
	}
	id := pol[0].ID.String()
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci/"+id+"/estado", url.Values{"activa": {"no"}}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Pausada", "Reactivar")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci/"+id+"/estado", url.Values{"activa": {"si"}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci/no-es-un-id/borrar", url.Values{}), 404)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci/"+id+"/borrar", url.Values{}), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Todavía no hay ninguna política")
	expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Borró una política de identidad de CI", "Pausó o reactivó")

	// Una política de toda la organización necesita al agente en la organización y se ve desde el proyecto como heredada.
	expect(t, e.cpost(t, "/orgs/equipo/identidad-ci", form(func(v url.Values) { v.Set("nombre", "Toda la org") })), 400, "no es de la organización")
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs/equipo/identidad-ci", form(func(v url.Values) { v.Set("nombre", "Toda la org") })), 303)
	expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Toda la org", "De toda la organización")
	// Desde el proyecto no se borra una política de toda la organización.
	pol, _ = e.q.ListTrustPoliciesOfProject(ctx, store.ListTrustPoliciesOfProjectParams{OrgID: org.ID, ProjectID: &proj.ID})
	orgWide := pol[0].ID.String()
	for _, action := range []string{"/borrar", "/estado"} {
		w := e.cpost(t, "/equipo/jig/ajustes/ci/"+orgWide+action, url.Values{"activa": {"no"}})
		expect(t, w, 303)
		expect(t, e.getAfter(t, "/equipo/jig/ajustes/ci", w), 200, "Esa política no existe", "Toda la org")
	}
	if left, err := e.q.ListTrustPoliciesOfProject(ctx, store.ListTrustPoliciesOfProjectParams{OrgID: org.ID, ProjectID: &proj.ID}); err != nil || len(left) != 1 || left[0].ID.String() != orgWide || !left[0].Enabled {
		t.Fatalf("la política de la organización sigue igual: %+v %v", left, err)
	}
}

func TestIdentidadDeCIPermisos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	proj, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})

	// Sin sesión: a entrar. Una persona sin rol de mantenedor no ve ni usa nada de esto.
	anon := e.anon(t, "/equipo/jig/ajustes/ci")
	if anon.Code != 303 && anon.Code != 401 && anon.Code != 404 {
		t.Errorf("anónimo: %d", anon.Code)
	}
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 403)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci", url.Values{"nombre": {"x"}}), 403)
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci/probar", url.Values{"token": {"a.b.c"}}), 403)
	expect(t, e.get(t, "/orgs/equipo/identidad-ci"), 404) // la pantalla de la organización es de sus dueños
	expect(t, e.cpost(t, "/orgs/equipo/identidad-ci", url.Values{"nombre": {"x"}}), 404)
	// Ni siquiera como mantenedor se crean políticas de toda la organización.
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &beto.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Identidad de CI")
	expect(t, e.get(t, "/orgs/equipo/identidad-ci"), 404)
}
