package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// Quien abrió un issue se entera cuando su arreglo sale en una versión; quien ya no lee el proyecto, no.
func TestAvisoDeArregloPublicado(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	// Publicar deja construyendo los archivos de cada versión en la carpeta de datos: se espera antes de borrarla.
	t.Cleanup(func() { e.srv.Wait(ctx) })
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(tag, tx string) {
		t.Helper()
		if w := e.post(t, "/equipo/jig/versiones", url.Values{"etiqueta": {tag}, "cambio": {tx}, "accion": {"publicar"}}, nil); w.Code >= 400 {
			t.Fatalf("publicar %s: %d %s", tag, w.Code, body(w))
		}
	}
	publish("v1", "1")
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Falla"}, "body": {"texto"}}); w.Code >= 400 {
		t.Fatalf("issue: %d", w.Code)
	}
	id := proyectoJig(t, e)
	if _, err := e.pool(t).Exec(ctx, `UPDATE issues SET author_id = $1, state = 'closed', close_reason = 'resolved' WHERE project_id = $2 AND number = 1`, luis.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state) VALUES ($1, $1, 1, 2, 'fixes', 'closed')`, id); err != nil {
		t.Fatal(err)
	}
	// En el jig de pruebas @3 revierte @2: una versión que llega a @3 no lleva el arreglo y no avisa; la de @2, sí.
	const notices = `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE n.subject = $1 AND u.handle = $2`
	publish("v3", "3")
	if n := e.cuenta(t, notices, "version v3 issue 1", "luis"); n != 0 {
		t.Errorf("avisó de un arreglo revertido: %d", n)
	}
	publish("v2", "2")
	if n := e.cuenta(t, notices, "version v2 issue 1", "luis"); n != 1 {
		t.Errorf("avisos a quien abrió el issue: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM notifications n WHERE n.subject LIKE $1`, "version v1 issue%"); n != 0 {
		t.Errorf("la primera versión avisó: %d", n)
	}
}
