package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/config"
	"jighub/internal/purgados"
)

// columnsWith son las columnas de texto de toda la base que hoy contienen mark, sin lo guardado por la cuarentena. Mira el esquema
// entero: una copia nueva en una tabla que nadie apuntó también sale.
func columnsWith(t *testing.T, w *wikiEnv, mark string) []string {
	t.Helper()
	ctx := context.Background()
	rows, err := w.pl.Query(ctx, `SELECT c.table_name::text, c.column_name::text FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = current_schema() AND t.table_type = 'BASE TABLE' AND c.data_type IN ('text', 'jsonb', 'ARRAY')
			AND c.table_name <> 'quarantine_stash' ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	type column struct{ Table, Name string }
	cols, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, c := range cols {
		if w.count(t, `SELECT count(*) FROM `+pgx.Identifier{c.Table}.Sanitize()+` WHERE strpos(`+pgx.Identifier{c.Name}.Sanitize()+`::text, $1) > 0`, mark) > 0 {
			found = append(found, c.Table+"."+c.Name)
		}
	}
	return found
}

func TestUnComentarioEliminadoSeApartaSoloConTodasSusCopias(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	ana := mustUser(t, w.env, "ana")
	w.as(w.ana)
	const mark = "zzborrado la clave del servidor estaba aqui"
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {mark}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = $1`, mark))
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"> " + mark + "\n\nzzrespuesta"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"zzajeno"}}), http.StatusSeeOther)
	// Esta cita no se puede separar: lo citado se repite fuera de ella.
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"> " + mark + "\n\nrepito: " + mark}}), http.StatusSeeOther)

	// Una copia en cada sitio donde puede quedar.
	id, project := comment.String(), w.project.ID
	w.sql(t, `UPDATE conv_comments SET anchor_ctx = jsonb_build_object('linea', $2::text) WHERE id = $1`, comment, mark)
	w.sql(t, `INSERT INTO conv_revisions (comment_id, rev, body, action, by_name) VALUES ($1, 1, $2, 'edit', 'ana')`, comment, mark+" antes")
	w.sql(t, `INSERT INTO conv_notices (project_id, recipient_user_id, kind, subject_kind, subject_key, comment_id, from_name, excerpt)
		VALUES ($1, $2, 'mention', 'issue', '1', $3, 'ana', $4)`, project, ana.ID, comment, mark)
	w.sql(t, `INSERT INTO notifications (user_id, project_id, kind, urgency, title, body, href) VALUES ($1, $2, 'mencion', 'inmediata', 'aviso', $3, $4)`,
		ana.ID, project, mark, issuesDeJig+"/1#c-"+id)
	w.sql(t, `INSERT INTO events (project_id, kind, title, body, dedupe_key) VALUES ($1, 'propuesta', 'evento', $2, $3)`,
		project, mark, "prueba:comentario:"+id)
	w.sql(t, `INSERT INTO webhooks (org_id, name, url, secret_sealed) SELECT org_id, 'w', 'https://example.com', '\x00' FROM projects WHERE id = $1`, project)
	w.sql(t, `INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, response_excerpt)
		SELECT id, gen_random_uuid(), 'comment.created', jsonb_build_object('data', jsonb_build_object('comment_id', $1::text, 'body', $2::text)), $2::text FROM webhooks`, id, mark)
	for _, table := range []string{"project_exports", "issue_exports"} {
		w.sql(t, `INSERT INTO `+table+` (project_id, requested_by, state, expires_at) VALUES ($1, $2, 'ready', now() + interval '1 day')`, project, ana.ID)
	}

	before := columnsWith(t, w, mark)
	for _, place := range []string{"conv_comments.anchor_ctx", "conv_comments.body", "conv_notices.excerpt", "conv_revisions.body",
		"events.body", "notifications.body", "webhook_deliveries.payload", "webhook_deliveries.response_excerpt"} {
		if !slices.Contains(before, place) {
			t.Fatalf("la prueba no sembró %s: %v", place, before)
		}
	}
	start := func() {
		t.Helper()
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	entry := purgados.NewRow(purgados.Comment, project, comment)
	for range 2 { // repetirlo no cambia nada
		listed(t, dir, entry)
		start()
		if found := columnsWith(t, w, mark); len(found) != 0 {
			t.Fatalf("sigue en %v", found)
		}
	}
	// El proyecto y lo demás siguen.
	page := w.as(w.ana).get(t, issuesDeJig+"/1")
	expect(t, page, http.StatusOK, "zzajeno")
	for _, gone := range []string{"zzborrado", "zzrespuesta"} { // lo citado se aparta con quien lo cita
		if strings.Contains(page.Body.String(), gone) {
			t.Errorf("la página enseña %s", gone)
		}
	}
	for _, table := range []string{"project_exports", "issue_exports"} {
		if w.count(t, `SELECT count(*) FROM `+table+` WHERE state = 'expired'`) != 1 {
			t.Errorf("%s: la exportación hecha sigue descargable", table)
		}
	}

	// Reversible: sin la línea, cada copia vuelve a su sitio.
	listed(t, dir)
	start()
	if after := columnsWith(t, w, mark); !slices.Equal(after, before) {
		t.Errorf("no volvió igual: %v, antes %v", after, before)
	}
	if n := w.count(t, `SELECT count(*) FROM quarantine_stash`); n != 0 {
		t.Errorf("quedó guardado: %d", n)
	}

	// Con la purga encendida se elimina de verdad y no queda ni lo guardado.
	listed(t, dir, entry)
	start()
	w.srv.Conversation().PurgeEnabled = true
	start()
	if n := w.count(t, `SELECT count(*) FROM conv_comments WHERE id = $1 AND (body <> '' OR purged_at IS NULL)`, comment); n != 0 {
		t.Error("no se eliminó")
	}
	if n := w.count(t, `SELECT count(*) FROM quarantine_stash WHERE comment_id = $1`, comment); n != 0 {
		t.Errorf("lo eliminado sigue guardado: %d", n)
	}
	for what, query := range map[string]string{
		"versiones": `SELECT count(*) FROM conv_revisions WHERE comment_id = $1::uuid`,
		"avisos":    `SELECT count(*) FROM conv_notices WHERE comment_id = $1::uuid AND excerpt <> ''`,
		"eventos":   `SELECT count(*) FROM events WHERE dedupe_key = 'prueba:comentario:' || $1::text AND body <> ''`,
		"bandeja":   `SELECT count(*) FROM notifications WHERE right(href, 36) = $1::text AND body <> ''`,
		"webhooks":  `SELECT count(*) FROM webhook_deliveries WHERE payload->'data'->>'comment_id' = $1::text AND (payload->'data' ? 'body' OR response_excerpt <> '')`,
	} {
		if n := w.count(t, query, id); n != 0 {
			t.Errorf("reapareció en %s: %d", what, n)
		}
	}
	// Ni dentro de una cita: el texto ajeno vuelve sin ella y el que no se puede separar sigue apartado y avisado.
	quoteGone := func(when string) {
		t.Helper()
		if found := columnsWith(t, w, mark); len(found) != 0 {
			t.Errorf("%s: la cita reapareció en %v", when, found)
		}
		if w.count(t, `SELECT count(*) FROM conv_comments WHERE body = E'> cita eliminada\n\nzzrespuesta'`) != 1 {
			t.Errorf("%s: el texto ajeno no volvió sin la cita", when)
		}
		if w.count(t, `SELECT count(*) FROM notifications WHERE title = 'Edita un texto tuyo que quedó apartado'`) == 0 {
			t.Errorf("%s: no se avisó a quien citaba", when)
		}
	}
	quoteGone("al eliminar")
	start() // otro arranque, con la misma lista
	quoteGone("en el siguiente arranque")
	// Sin las líneas ya aplicadas no se abre, y nada de lo eliminado vuelve.
	listed(t, dir)
	if err := w.srv.ReapplyPurged(ctx); !errors.Is(err, purgados.ErrLost) {
		t.Errorf("con la lista vacía: %v", err)
	}
	quoteGone("con la lista perdida")
}

// Donde no se sabe dónde quedó una copia, se cierra el proyecto como antes.
func TestUnCambioSugeridoEliminadoCierraElProyecto(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"```suggestion\nzzsugerido\n```"}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE strpos(body, 'zzsugerido') > 0`))
	listed(t, dir, purgados.NewRow(purgados.Comment, w.project.ID, comment))
	start := func() {
		t.Helper()
		if err := w.srv.ReapplyPurged(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// En un issue no hay dónde aplicarlo: se aparta solo.
	start()
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusOK)
	if found := columnsWith(t, w, "zzsugerido"); len(found) != 0 {
		t.Errorf("sigue en %v", found)
	}
	// En un cambio pudo aplicarse al código: se cierra.
	w.sql(t, `UPDATE conv_comments SET subject_kind = 'land', subject_key = '1' WHERE id = $1`, comment)
	start()
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusNotFound)
	if n := w.count(t, `SELECT count(*) FROM quarantine_stash`); n != 0 {
		t.Errorf("se vació algo de un proyecto que va cerrado: %d", n)
	}
}

// Sin haber pasado por la cuarentena (la purga ya encendida al restaurar) las citas se quitan igual.
func TestAlVolverAEliminarSeQuitanLasCitas(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	w.as(w.ana)
	const mark = "zzborrado la clave del servidor estaba aqui"
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {mark}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = $1`, mark))
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"> " + mark + "\n\nzzrespuesta"}}), http.StatusSeeOther)
	listed(t, dir, purgados.NewRow(purgados.Comment, w.project.ID, comment))
	w.srv.Conversation().PurgeEnabled = true
	if err := w.srv.ReapplyPurged(context.Background()); err != nil {
		t.Fatal(err)
	}
	if found := columnsWith(t, w, mark); len(found) != 0 {
		t.Errorf("la cita sigue en %v", found)
	}
	expect(t, w.as(w.ana).get(t, issuesDeJig+"/1"), http.StatusOK, "cita eliminada", "zzrespuesta")
}

func TestElTextoDeUnaRevisionSeApartaSolo(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	w.as(w.ana)
	const mark = "zzborrado el reparo citaba la clave"
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	w.sql(t, `INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_name, body) VALUES ($1, 1, 'concern', 'user', 'ana', $2)`, w.project.ID, mark)
	review := uuid.MustParse(w.text(t, `SELECT id::text FROM land_reviews WHERE body = $1`, mark))
	w.sql(t, `INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
		VALUES ($1, 'land', '1', 'concern', 'user', 'ana', jsonb_build_object('review', $2::text, 'body', $3::text))`, w.project.ID, review.String(), mark)
	before := columnsWith(t, w, mark)
	entry := purgados.NewReview(w.project.ID, review, "body")
	start := func(entries ...purgados.Entry) {
		t.Helper()
		listed(t, dir, entries...)
		if err := w.srv.ReapplyPurged(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	start(entry)
	if found := columnsWith(t, w, mark); len(found) != 0 {
		t.Fatalf("sigue en %v", found)
	}
	expect(t, w.as(w.ana).get(t, issuesDeJig+"/1"), http.StatusOK)
	start()
	if after := columnsWith(t, w, mark); !slices.Equal(after, before) {
		t.Errorf("no volvió igual: %v, antes %v", after, before)
	}
	start(entry)
	w.srv.Conversation().PurgeEnabled = true
	start(entry)
	start(entry)
	if found := columnsWith(t, w, mark); len(found) != 0 {
		t.Errorf("lo eliminado reapareció en %v", found)
	}
}

func TestUnTituloAnteriorSeApartaSolo(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	w.as(w.ana)
	const mark = "zzborrado titulo con la clave"
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {mark}, "body": {"cuerpo"}}), http.StatusSeeOther)
	entry := purgados.NewRow(purgados.IssueTitle, w.project.ID, uuid.Nil)
	entry.Number = 1
	if err := w.pl.QueryRow(ctx, `SELECT created_at FROM issues WHERE title = $1`, mark).Scan(&entry.From); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `UPDATE issues SET title = 'otro titulo' WHERE title = $1`, mark)
	if err := w.pl.QueryRow(ctx, `INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
		VALUES ($1, 'issue', '1', 'renamed', 'user', 'ana', jsonb_build_object('from', $2::text, 'to', 'otro titulo')) RETURNING created_at`,
		w.project.ID, mark).Scan(&entry.To); err != nil {
		t.Fatal(err)
	}
	before := columnsWith(t, w, mark)
	start := func(entries ...purgados.Entry) {
		t.Helper()
		listed(t, dir, entries...)
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	start(entry)
	if found := columnsWith(t, w, mark); len(found) != 0 {
		t.Fatalf("sigue en %v", found)
	}
	expect(t, w.as(w.ana).get(t, issuesDeJig+"/1"), http.StatusOK, "otro titulo")
	start()
	if after := columnsWith(t, w, mark); !slices.Equal(after, before) {
		t.Errorf("no volvió igual: %v, antes %v", after, before)
	}
	start(entry)
	w.srv.Conversation().PurgeEnabled = true
	start(entry)
	start(entry)
	if found := columnsWith(t, w, mark); len(found) != 0 {
		t.Errorf("lo eliminado reapareció en %v", found)
	}
}

func TestLaCopiaDeLoQueEntroSeApartaSola(t *testing.T) {
	contentAside(t, purgados.Entered, "merged")
}

// Sin unir y sin tronco en jig: con purged_bytes puesto no se puede unir vacía.
func TestLosArchivosDeUnaVersionSinUnirSeApartanSolos(t *testing.T) {
	contentAside(t, purgados.Content, "open")
}

func contentAside(t *testing.T, kind purgados.Kind, state string) {
	t.Helper()
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	const mark = "zzborrado codigo con la clave"
	var revision uuid.UUID
	if err := w.pl.QueryRow(ctx, `WITH p AS (INSERT INTO proposals (project_id, number, title, state, base_tx, author_kind, author_name)
			VALUES ($1, 1, 'una propuesta', $2, 1, 'user', 'ana') RETURNING id)
		INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, 'ana' FROM p RETURNING id`, w.project.ID, state).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `INSERT INTO proposal_changes (revision_id, position, path, op, new_content, diff)
		VALUES ($1, 0, 'a.txt', 'add', convert_to($2::text, 'UTF8'), $2::text)`, revision, mark)
	entry := purgados.NewRow(kind, w.project.ID, revision)
	start := func(entries ...purgados.Entry) {
		t.Helper()
		listed(t, dir, entries...)
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const left = `SELECT count(*) FROM proposal_changes WHERE revision_id = $1 AND (new_content IS NOT NULL OR diff <> '')`
	start(entry)
	if n := w.count(t, left, revision); n != 0 {
		t.Fatalf("sigue el contenido: %d", n)
	}
	start()
	if n := w.count(t, `SELECT count(*) FROM proposal_changes WHERE revision_id = $1 AND purged_bytes IS NULL AND diff = $2
		AND new_content = convert_to($2::text, 'UTF8')`, revision, mark); n != 1 {
		t.Error("no volvió igual")
	}
	start(entry)
	w.srv.Conversation().PurgeEnabled = true
	start(entry)
	start(entry)
	// Eliminar los archivos quita las filas; la copia de lo que entró las deja vacías.
	if n := w.count(t, left, revision); n != 0 {
		t.Errorf("lo eliminado reapareció: %d", n)
	}
}

func TestUnaPaginaDeLaWikiEliminadaSeApartaSola(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	const mark = "zzborrado la clave del servidor estaba aqui"
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {mark}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = $1`, mark))
	// Lo mismo que una página: texto de un sujeto de la wiki.
	w.sql(t, `UPDATE conv_comments SET subject_kind = 'wiki' WHERE id = $1`, comment)
	before := columnsWith(t, w, mark)
	start := func(entries ...purgados.Entry) {
		t.Helper()
		listed(t, dir, entries...)
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	entry := purgados.NewRow(purgados.Comment, w.project.ID, comment)
	start(entry)
	if found := columnsWith(t, w, mark); len(found) != 0 {
		t.Fatalf("sigue en %v", found)
	}
	expect(t, w.as(w.ana).get(t, issuesDeJig+"/1"), http.StatusOK)
	start()
	if after := columnsWith(t, w, mark); !slices.Equal(after, before) {
		t.Errorf("no volvió igual: %v, antes %v", after, before)
	}
	// Con una copia en un sitio que no se sabe vaciar, se cierra.
	w.sql(t, `UPDATE issues SET title = $1`, mark)
	start(entry)
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusNotFound)
}

func TestLoCitadoEntreRevisionesYComentariosSeApartaJunto(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	w.as(w.ana)
	const mark = "zzborrado la clave del servidor estaba aqui"
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {mark}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = $1`, mark))
	// Una revisión que cita el comentario y un resumen por lotes del mismo cambio.
	w.sql(t, `INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_name, body) VALUES ($1, 1, 'concern', 'user', 'ana', '> ' || $2::text)`, w.project.ID, mark)
	const summary = "zzresumen con la otra clave del servidor"
	entry := purgados.NewRow(purgados.Summary, w.project.ID, uuid.Nil)
	entry.Number = 1
	if err := w.pl.QueryRow(ctx, `INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
		VALUES ($1, 'land', '1', 'review_submitted', 'user', 'ana', jsonb_build_object('body', $2::text)) RETURNING created_at`,
		w.project.ID, summary).Scan(&entry.From); err != nil {
		t.Fatal(err)
	}
	quoted := purgados.NewRow(purgados.Comment, w.project.ID, comment)
	before, beforeSummary := columnsWith(t, w, mark), columnsWith(t, w, summary)
	start := func(entries ...purgados.Entry) {
		t.Helper()
		listed(t, dir, entries...)
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	start(quoted, entry)
	if found := append(columnsWith(t, w, mark), columnsWith(t, w, summary)...); len(found) != 0 {
		t.Fatalf("sigue en %v", found)
	}
	expect(t, w.as(w.ana).get(t, issuesDeJig+"/1"), http.StatusOK)
	start()
	if a, b := columnsWith(t, w, mark), columnsWith(t, w, summary); !slices.Equal(a, before) || !slices.Equal(b, beforeSummary) {
		t.Errorf("no volvió igual: %v %v", a, b)
	}
	w.srv.Conversation().PurgeEnabled = true
	start(quoted, entry)
	start(quoted, entry) // otro arranque, con la misma lista
	if found := append(columnsWith(t, w, mark), columnsWith(t, w, summary)...); len(found) != 0 {
		t.Errorf("lo eliminado reapareció en %v", found)
	}
}

func TestLosFragmentosDeUnaCuentaApartadaVanConElla(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	carla := mustUser(t, w.env, "carla")
	w.sql(t, `INSERT INTO snippets (key, owner_id, created_by_name, visibility) VALUES ('abcdefghijklmnopqrstuv', $1, 'carla', 'publico')`, carla.ID)
	start := func(entries ...purgados.Entry) {
		t.Helper()
		listed(t, dir, entries...)
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const aside = `SELECT count(*) FROM snippets WHERE owner_id = $1 AND quarantined_at IS NOT NULL`
	start(purgados.NewRow(purgados.Account, uuid.Nil, carla.ID))
	if n := w.count(t, aside, carla.ID); n != 1 {
		t.Errorf("fragmentos apartados: %d", n)
	}
	start()
	if n := w.count(t, aside, carla.ID); n != 0 {
		t.Errorf("siguen apartados: %d", n)
	}
}
