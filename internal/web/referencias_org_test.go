package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Las define un dueño, valen en sus proyectos, la del proyecto gana y quien no es de la organización ve el enlace pero no la
// lista. docs/diseno/referencias-automaticas.md.
func TestReferenciasDeOrganizacionDesdeLaWeb(t *testing.T) {
	e := newSubEnv(t) // ana, dueña de «equipo» (pública), con el proyecto «jig»
	ctx := context.Background()
	const orgPage = "/orgs/equipo/referencias"
	const settings = "/equipo/jig/ajustes/referencias"
	const count = `SELECT count(*) FROM org_autolinks`
	rule := func(prefix, host string) url.Values {
		return url.Values{"prefijo": {prefix}, "direccion": {"https://" + host + "/<num>"}}
	}
	const orgHref, ownHref = `href="https://org.example/`, `href="https://proyecto.example/`

	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	expect(t, e.get(t, orgPage), 200, "Todavía no hay ninguna")
	expect(t, e.cpost(t, orgPage, rule("CRM-", "org.example")), http.StatusSeeOther)
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Uno"}, "body": {"Ver CRM-7"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/issues/1"), 200, orgHref+`7"`)

	// La del proyecto con el mismo prefijo gana, también en lo ya escrito.
	expect(t, e.cpost(t, settings, rule("CRM-", "proyecto.example")), http.StatusSeeOther)
	if b := expect(t, e.get(t, "/equipo/jig/issues/1"), 200, ownHref+`7"`); strings.Contains(b, orgHref) {
		t.Error("enlazó con la de la organización")
	}
	expect(t, e.get(t, settings), 200, "De la organización", "Gana la del proyecto")

	// Editar la del proyecto sin quitarla.
	var own, id string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM project_autolinks`).Scan(&own); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, settings+"/"+own+"/editar", rule("OT-", "proyecto.example")), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/issues/1"), 200, orgHref+`7"`)

	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM org_autolinks`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, orgPage+"/"+id+"/editar", rule("CRM-", "nuevo.example")), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/issues/1"), 200, `href="https://nuevo.example/7"`)
	e.cpost(t, orgPage+"/"+id+"/editar", url.Values{"prefijo": {"CRM-"}, "direccion": {"javascript:alert(<num>)"}})
	if n := e.cuenta(t, count+` WHERE url_template LIKE 'https://nuevo.example/%'`); n != 1 {
		t.Error("guardó una dirección que no vale")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action IN ('org.autolink.added', 'org.autolink.changed', 'project.autolink.changed')`); n != 3 {
		t.Errorf("auditoría: %d", n)
	}

	// Un miembro que no es dueño y alguien de fuera que administra el proyecto: no ven la página ni cambian nada.
	owner := e.cookie
	e.addUser(t, "leo", "maintainer", false)
	nina := e.addUser(t, "nina", "", false)
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT org_id, id, $1, 'maintainer' FROM projects WHERE slug = 'jig'`, nina.ID)
	for _, who := range []string{"leo", "nina"} {
		e.cookie = e.loginAs(t, who)
		expect(t, e.get(t, orgPage), http.StatusNotFound)
		e.cpost(t, orgPage, rule("MIA-", "mia.example"))
		e.cpost(t, orgPage+"/"+id+"/editar", rule("MIA-", "mia.example"))
		e.cpost(t, orgPage+"/"+id+"/quitar", url.Values{})
		if n := e.cuenta(t, count+` WHERE prefix = 'CRM-'`); n != 1 || e.cuenta(t, count) != 1 {
			t.Errorf("%s cambió las reglas de la organización", who)
		}
	}
	// nina ve el enlace, no la lista.
	expect(t, e.get(t, "/equipo/jig/issues/1"), 200, `href="https://nuevo.example/7"`)
	if b := expect(t, e.get(t, settings), 200); strings.Contains(b, "De la organización") || strings.Contains(b, "nuevo.example") {
		t.Error("enseña la lista de la organización a quien no es de ella")
	}
	e.cookie = owner

	// Tras un traspaso dejan de aplicar las de la organización vieja.
	org := mustOrg(t, e.env)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.q.ListOrgAutolinksOfProject(ctx, p.ID); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `DELETE FROM project_roles WHERE project_id = $1`, p.ID) // como en el traspaso: los accesos directos no viajan
	e.sql(t, `UPDATE projects SET org_id = (SELECT id FROM organizations WHERE slug = 'otra') WHERE id = $1`, p.ID)
	if got, err := e.q.ListOrgAutolinksOfProject(ctx, p.ID); err != nil || len(got) != 0 {
		t.Error("siguen las de la organización vieja", got, err)
	}
}
