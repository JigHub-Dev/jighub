package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/tokens"
)

// Lo que se borra de las tablas nuevas tampoco vuelve al restaurar un respaldo anterior: cada prueba guarda las filas, borra
// por la web, las repone como lo haría una restauración (sin las líneas de purged_log) y vuelve a aplicar la lista.

func restoreAndReapply(t *testing.T, e *env, queries ...string) {
	t.Helper()
	for _, q := range append(queries, `DELETE FROM purged_log`) {
		if _, err := e.pool(t).Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	e.srv.Conversation().PurgeEnabled = true // la lista solo se aplica con la eliminación encendida
	if err := e.srv.ReapplyPurged(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func saveRows(t *testing.T, e *env, queries ...string) {
	t.Helper()
	for _, q := range queries {
		if _, err := e.pool(t).Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestRestaurarNoDevuelveLaImagenBorradaDeLaWiki(t *testing.T) {
	w := newWikiEnv(t)
	expect(t, w.as(w.carla).upload(t, photo(t)), http.StatusSeeOther)
	img := wikiBase + "/-/imagen/" + w.text(t, `SELECT id::text FROM wiki_images`)
	saveRows(t, w.env, `CREATE TABLE bk_img AS SELECT * FROM wiki_images`)
	expect(t, w.as(w.ana).cpost(t, img+"/borrar", url.Values{}), http.StatusSeeOther)
	expect(t, w.get(t, img), http.StatusNotFound)

	restoreAndReapply(t, w.env, `INSERT INTO wiki_images SELECT * FROM bk_img`)
	expect(t, w.as(w.ana).get(t, img), http.StatusNotFound)
}

func TestRestaurarNoDevuelveLaPaginaEliminadaDeLaWiki(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana).create(t, "zzpaginasecreta", "zzcuerpo", "")
	slug := w.text(t, `SELECT slug FROM wiki_pages`)
	id := w.text(t, `SELECT comment_id::text FROM wiki_pages`)
	saveRows(t, w.env, `CREATE TABLE bk_p AS SELECT * FROM wiki_pages`, `CREATE TABLE bk_r AS SELECT * FROM wiki_revisions`,
		`CREATE TABLE bk_c AS SELECT * FROM conv_comments WHERE subject_kind = 'wiki'`)
	w.srv.Conversation().PurgeEnabled = true
	expect(t, w.cpost(t, wikiBase+"/"+slug+"/borrar", w.seen(t, slug, url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
	expect(t, w.cpost(t, "/equipo/jig/ajustes/borrado/eliminar", url.Values{"confirmar": {"si"}, "id": {id}}), http.StatusSeeOther)
	if n := w.count(t, `SELECT count(*) FROM wiki_pages`); n != 0 {
		t.Fatalf("al eliminar quedan %d páginas", n)
	}

	restoreAndReapply(t, w.env,
		`UPDATE conv_comments c SET body = b.body, deleted_at = NULL, deleted_by = b.deleted_by, deleted_by_author = b.deleted_by_author,
			purged_at = NULL, held_bytes = b.held_bytes FROM bk_c b WHERE c.id = b.id`,
		`INSERT INTO wiki_pages SELECT * FROM bk_p`, `INSERT INTO wiki_revisions SELECT * FROM bk_r`)
	if n := w.count(t, `SELECT count(*) FROM wiki_pages`); n != 0 {
		t.Errorf("la página eliminada volvió: %d", n)
	}
	if list := body(w.get(t, wikiBase)); strings.Contains(list, "zzpaginasecreta") {
		t.Error("el título de la página eliminada vuelve a verse en la wiki")
	}
}

func TestRestaurarNoDevuelveElMotivoDeUnaVersionEliminadaDeLaWiki(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana).create(t, "Notas", "zzclave", "zzmotivosecreto")
	slug := w.text(t, `SELECT slug FROM wiki_pages`)
	com := "/equipo/jig/comentarios/" + w.text(t, `SELECT comment_id::text FROM wiki_pages`)
	saveRows(t, w.env, `CREATE TABLE bk_p AS SELECT * FROM wiki_pages`, `CREATE TABLE bk_r AS SELECT * FROM wiki_revisions`,
		`CREATE TABLE bk_c AS SELECT * FROM conv_comments WHERE subject_kind = 'wiki'`)
	expect(t, w.cpost(t, wikiBase+"/"+slug, w.seen(t, slug, url.Values{"titulo": {"Notas"}, "texto": {"limpio"}})), http.StatusSeeOther)
	found := versionForm.FindStringSubmatch(body(w.get(t, com+"/historial")))
	if found == nil {
		t.Fatal("falta el formulario de la versión")
	}
	expect(t, w.cpost(t, found[1], url.Values{"confirmar": {"si"}}), http.StatusSeeOther)
	const left = `SELECT count(*) FROM wiki_revisions WHERE note LIKE '%zzmotivosecreto%'`
	if n := w.count(t, left); n != 0 {
		t.Fatalf("al eliminar queda el motivo: %d", n)
	}

	restoreAndReapply(t, w.env,
		`DELETE FROM conv_revisions r USING bk_c b WHERE r.comment_id = b.id`,
		`UPDATE conv_comments c SET body = b.body, rev = b.rev, edited_at = b.edited_at FROM bk_c b WHERE c.id = b.id`,
		`DELETE FROM wiki_revisions`, `INSERT INTO wiki_revisions SELECT * FROM bk_r`,
		`UPDATE wiki_pages p SET rev = b.rev FROM bk_p b WHERE p.id = b.id`)
	if n := w.count(t, `SELECT count(*) FROM conv_comments WHERE body LIKE '%zzclave%'`); n != 0 {
		t.Errorf("el texto eliminado volvió: %d", n)
	}
	if n := w.count(t, left); n != 0 {
		t.Errorf("el motivo de la versión eliminada volvió: %d", n)
	}
}

func TestRestaurarNoDevuelveLaEjecucionBorrada(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	run, err := r.ejecutar(r.colaboradora(), 3)
	if err != nil {
		t.Fatal(err)
	}
	r.sql(t, `UPDATE task_runs SET state = 'ok', finished_at = now()`)
	r.sql(t, `INSERT INTO task_run_log (org_id, run_id, pos, data) VALUES ($1, $2, 0, 'zzclave')`, r.proj.OrgID, run.ID)
	dir := filepath.Join(r.srv.TaskRuns().DataDir, "runs", r.proj.ID.String(), run.ID.String())
	files := func() {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files()
	saveRows(t, r.env, `CREATE TABLE bk_run AS SELECT * FROM task_runs`, `CREATE TABLE bk_log AS SELECT * FROM task_run_log`)
	expect(t, r.postForm(t, "/equipo/jig/tareas/ejecuciones/"+run.ID.String()+"/borrar", url.Values{}), http.StatusSeeOther)
	if n := taskRows(t, r.env, "true"); n != 0 {
		t.Fatalf("no se borró: %d", n)
	}

	files()
	restoreAndReapply(t, r.env, `INSERT INTO task_runs OVERRIDING SYSTEM VALUE SELECT * FROM bk_run`,
		`INSERT INTO task_run_log OVERRIDING SYSTEM VALUE SELECT * FROM bk_log`)
	if n := taskRows(t, r.env, "true") + r.cuenta(t, `SELECT count(*) FROM task_run_log`); n != 0 {
		t.Errorf("la ejecución borrada volvió: %d filas", n)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("vuelven sus archivos: %v", err)
	}
}

func TestRestaurarNoDevuelveElReporteDeSeguridadBorrado(t *testing.T) {
	e, owner, luis, _, _ := secEnv(t)
	luis()
	page := e.secSend(t, "zzfallo")
	expect(t, e.post(t, page+"/mensaje", url.Values{"texto": {"zzmensaje"}}, nil), http.StatusSeeOther)
	saveRows(t, e, `CREATE TABLE bk_rep AS SELECT * FROM security_reports`, `CREATE TABLE bk_msg AS SELECT * FROM security_report_messages`)
	viaAPI := e.secSend(t, "zzotrofallo")
	saveRows(t, e, `DROP TABLE bk_rep`, `CREATE TABLE bk_rep AS SELECT * FROM security_reports`)
	owner()
	expect(t, e.post(t, page+"/borrar", url.Values{"confirmar": {"1"}}, nil), http.StatusSeeOther)
	expect(t, e.get(t, page), http.StatusNotFound)
	ana := mustUser(t, e, "ana")
	raw, _, err := tokens.New(e.pool(t), authz.New(e.q)).Create(context.Background(), accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: "reportes", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectSecurityReports}})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodDelete, origin+"/api/v1/projects/equipo/jig/security-reports/"+path.Base(viaAPI), nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	res := httptest.NewRecorder()
	e.h.ServeHTTP(res, req)
	expect(t, res, http.StatusNoContent)

	restoreAndReapply(t, e, `INSERT INTO security_reports OVERRIDING SYSTEM VALUE SELECT * FROM bk_rep`,
		`INSERT INTO security_report_messages OVERRIDING SYSTEM VALUE SELECT * FROM bk_msg`)
	expect(t, e.get(t, page), http.StatusNotFound)
	expect(t, e.get(t, viaAPI), http.StatusNotFound)
	if n := e.cuenta(t, `SELECT count(*) FROM security_report_messages`); n != 0 {
		t.Errorf("volvieron %d mensajes", n)
	}
}
