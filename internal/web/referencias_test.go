package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestReferenciasAutomaticasDesdeLaWeb(t *testing.T) {
	e := newSubEnv(t) // ana, dueña de «equipo», con el proyecto «jig»
	ctx := context.Background()
	const page = "/equipo/jig/ajustes/referencias"
	const count = `SELECT count(*) FROM project_autolinks`
	valid := url.Values{"prefijo": {"JIRA-"}, "direccion": {"https://ejemplo.atlassian.net/browse/JIRA-<num>"}}

	expect(t, e.get(t, page), 200, "Referencias automáticas", "Todavía no hay ninguna")

	// Quien no administra el proyecto ni ve la pantalla ni cambia nada.
	owner := e.cookie
	beto := e.addUser(t, "beto", "contributor", false)
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, page), http.StatusNotFound) // el proyecto es privado y aún no tiene rol en él: no existe
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e.env).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, page), http.StatusForbidden)
	e.cpost(t, page, valid)
	if n := e.cuenta(t, count); n != 0 {
		t.Fatalf("un colaborador añadió una referencia: %d", n)
	}
	e.cookie = owner

	for _, u := range []string{"javascript:alert(<num>)", "data:text/html,<num>", "https://yo:clave@ejemplo.com/<num>", "https://<num>.ejemplo.com/", "https://ejemplo.com/"} {
		e.cpost(t, page, url.Values{"prefijo": {"JIRA-"}, "direccion": {u}})
		if n := e.cuenta(t, count); n != 0 {
			t.Fatalf("se guardó %q", u)
		}
	}

	expect(t, e.cpost(t, page, valid), http.StatusSeeOther)
	e.cpost(t, page, valid) // el prefijo no se repite
	if n := e.cuenta(t, count); n != 1 {
		t.Fatalf("referencias: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'project.autolink.added'`); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}

	const link = `href="https://ejemplo.atlassian.net/browse/JIRA-`
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Arregla JIRA-8"}, "body": {"Ver JIRA-7 y `JIRA-9`"}}), http.StatusSeeOther)
	body := expect(t, e.get(t, "/equipo/jig/issues/1"), 200, link+`7"`, link+`8"`)
	if strings.Contains(body, link+`9"`) {
		t.Error("enlazó dentro de código")
	}

	items, err := e.q.ListProjectAutolinks(ctx, p.ID)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	remove := page + "/" + items[0].ID.String() + "/quitar"
	e.cookie = e.loginAs(t, "beto")
	e.cpost(t, remove, url.Values{})
	if n := e.cuenta(t, count); n != 1 {
		t.Fatal("un colaborador quitó una referencia")
	}
	e.cookie = owner
	expect(t, e.cpost(t, remove, url.Values{}), http.StatusSeeOther)
	if n := e.cuenta(t, count); n != 0 {
		t.Fatal("no se quitó")
	}
	if b := expect(t, e.get(t, "/equipo/jig/issues/1"), 200); strings.Contains(b, link) {
		t.Error("sin reglas seguía enlazando")
	}
}

// La página de una versión enlaza las referencias del proyecto en el título y en las notas.
func TestReferenciasAutomaticasEnUnaVersion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "titulo": {"Cierra OPS-1"}, "notas": {"Arregla OPS-2."}, "cambio": {"1"}, "accion": {"publicar"}}), http.StatusSeeOther)
	if b := body(e.get(t, "/equipo/jig/versiones/v0.1")); strings.Contains(b, "ejemplo.com/t/") {
		t.Fatalf("sin reglas no enlaza")
	}
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO project_autolinks (project_id, prefix, url_template)
		SELECT id, 'OPS-', 'https://ejemplo.com/t/<num>' FROM projects WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/versiones/v0.1"), http.StatusOK, `href="https://ejemplo.com/t/1">OPS-1</a>`, `href="https://ejemplo.com/t/2">OPS-2</a>`)
}
