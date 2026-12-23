package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/store"
)

func TestSeccionesEnSoloLectura(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	const base, screen = "/equipo/jig", "/equipo/jig/ajustes/secciones"
	count := func(sql string) (n int) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, sql, p.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect(t, e.cpost(t, base+"/wiki", url.Values{"titulo": {"Inicio"}, "texto": {"Hola"}}), 303)
	expect(t, e.cpost(t, base+"/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Antes de cerrar"}, "texto": {"texto"}}), 303)
	expect(t, e.cpost(t, base+"/discusiones/1/comentarios", url.Values{"body": {"una respuesta"}}), 303)
	var comment string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_comments WHERE project_id = $1 AND subject_kind = 'discussion' AND role = 'comment' LIMIT 1`, p.ID).Scan(&comment); err != nil {
		t.Fatal(err)
	}

	on := url.Values{"issues": {"on"}, "wiki": {"on"}, "discusiones": {"on"}}
	locked := url.Values{"issues": {"on"}, "wiki": {"on"}, "discusiones": {"on"}, "wiki_lectura": {"on"}, "discusiones_lectura": {"on"}}
	expect(t, e.cpost(t, screen, locked), 303)
	if n := count(`SELECT count(*) FROM projects WHERE id = $1 AND wiki_read_only AND discussions_read_only`); n != 1 {
		t.Fatal("no quedaron en solo lectura")
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE action = 'project.sections' AND resource_id = (SELECT slug FROM projects WHERE id = $1)`); n != 1 {
		t.Errorf("el cambio se audita: %d", n)
	}

	// Se ve.
	expect(t, e.get(t, base+"/wiki/inicio"), 200, "Hola", "solo lectura")
	expect(t, e.get(t, base+"/discusiones/1"), 200, "Antes de cerrar", "una respuesta", "solo lectura")
	// No se escribe.
	expect(t, e.cpost(t, base+"/wiki", url.Values{"titulo": {"Otra"}, "texto": {"texto"}}), 403, "solo lectura")
	expect(t, e.cpost(t, base+"/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Otra más"}, "texto": {"texto"}}), 403, "solo lectura")
	expect(t, e.cpost(t, base+"/discusiones/1/comentarios", url.Values{"body": {"no entra"}}), 403, "solo lectura")
	// La ruta de un comentario no dice la sección: la frena la conversación.
	expect(t, e.cpost(t, base+"/comentarios/"+comment+"/borrar", url.Values{}), 403, "solo lectura")
	if n := count(`SELECT count(*) FROM discussions WHERE project_id = $1`); n != 1 {
		t.Errorf("no se abrió nada: %d", n)
	}
	if n := count(`SELECT count(*) FROM conv_comments WHERE project_id = $1 AND subject_kind = 'discussion' AND role = 'comment' AND deleted_at IS NULL`); n != 1 {
		t.Errorf("ni se respondió ni se borró: %d", n)
	}

	// Con escritura otra vez, entra.
	expect(t, e.cpost(t, screen, on), 303)
	expect(t, e.cpost(t, base+"/discusiones/1/comentarios", url.Values{"body": {"ya entra"}}), 303)
}
