package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestSeccionesApagadas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	owner := e.cookie
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p.ID)
	const base, screen = "/equipo/jig", "/equipo/jig/ajustes/secciones"
	count := func(sql string) (n int) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, sql, p.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	state := func() (issuesOff, wikiOff, discussionsOn bool) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, `SELECT issues_off, wiki_off, discussions_on FROM projects WHERE id = $1`, p.ID).Scan(&issuesOff, &wikiOff, &discussionsOn); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Sin ajuste, todo encendido; se escribe algo para ver luego que sigue ahí.
	if i, w, d := state(); i || w || !d {
		t.Fatalf("por omisión todo encendido: %v %v %v", i, w, d)
	}
	expect(t, e.cpost(t, base+"/issues", url.Values{"titulo": {"Antes de apagar"}, "body": {"texto"}}), 303)
	expect(t, e.cpost(t, base+"/issues/1/comentarios", url.Values{"body": {"un comentario"}}), 303)
	expect(t, e.cpost(t, base+"/wiki", url.Values{"titulo": {"Inicio"}, "texto": {"Hola"}}), 303)
	var comment string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue' AND role = 'comment' LIMIT 1`, p.ID).Scan(&comment); err != nil {
		t.Fatal(err)
	}

	// Quien no administra no las cambia.
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "leo")
	expect(t, e.get(t, screen), 403)
	expect(t, e.cpost(t, screen, url.Values{}), 303)
	if i, w, d := state(); i || w || !d {
		t.Fatalf("sin permiso no cambia nada: %v %v %v", i, w, d)
	}
	e.cookie = owner

	expect(t, e.get(t, screen), 200, `name="issues"`, `name="wiki"`, `name="discusiones"`)
	expect(t, e.cpost(t, screen, url.Values{}), 303)
	if i, w, d := state(); !i || !w || d {
		t.Fatalf("apagadas: %v %v %v", i, w, d)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'project.sections' AND resource_id = (SELECT slug FROM projects WHERE id = $1)`); n != 1 {
		t.Errorf("el cambio se audita: %d", n)
	}
	b := expect(t, e.get(t, screen), 200)
	for _, gone := range []string{`href="` + base + `/issues"`, `href="` + base + `/wiki"`, `href="` + base + `/ajustes/discusiones"`} {
		if strings.Contains(b, gone) {
			t.Errorf("sigue en la navegación: %s", gone)
		}
	}
	for _, path := range []string{"/issues", "/issues/1", "/issues/nuevo", "/issues/tablero", "/hitos", "/filtros", "/preguntas", "/wiki", "/wiki/inicio", "/wiki/nueva", "/discusiones", "/discusiones/nueva", "/discusiones.atom"} {
		expect(t, e.get(t, base+path), 404, "Esta sección está apagada")
		expect(t, e.anon(t, base+path), 404)
	}
	expect(t, e.cpost(t, base+"/issues", url.Values{"titulo": {"Apagados"}, "body": {""}}), 404)
	expect(t, e.cpost(t, base+"/issues/1/comentarios", url.Values{"body": {"no entra"}}), 404)
	expect(t, e.cpost(t, base+"/wiki", url.Values{"titulo": {"Otra"}, "texto": {"texto"}}), 404)
	// Las rutas de un comentario no dicen de qué sección es: se mira el asunto.
	expect(t, e.cpost(t, base+"/comentarios/"+comment+"/borrar", url.Values{}), 404)

	// Quien no ve el proyecto recibe lo mismo de siempre: no se le dice que hay una sección apagada.
	e.exec(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p.ID)
	if b := expect(t, e.anon(t, base+"/issues"), 404); strings.Contains(b, "apagada") {
		t.Error("a quien no ve el proyecto no se le cuenta nada de sus secciones")
	}

	// Encendidas, vuelve todo.
	expect(t, e.cpost(t, screen, url.Values{"issues": {"on"}, "wiki": {"on"}, "discusiones": {"on"}}), 303)
	expect(t, e.get(t, base+"/issues/1"), 200, "Antes de apagar", "un comentario")
	expect(t, e.get(t, base+"/wiki/inicio"), 200, "Hola")
	expect(t, e.get(t, base+"/discusiones"), 200, "Discusiones")
	if n := count(`SELECT count(*) FROM issues WHERE project_id = $1`); n != 1 {
		t.Errorf("con los issues apagados no se escribió nada: %d issues", n)
	}
}
