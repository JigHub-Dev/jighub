package web_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// Al volver a aplicar sobre la copia de un issue convertido, lo que se le añadió detrás se queda, como al eliminar.
func TestLoAnadidoAlIssueConvertidoSeQuedaAlRestaurar(t *testing.T) {
	e, _, _ := discEnv(t)
	ctx := context.Background()
	const secret, added = "zzclaveconvertida", "zzanadidodespues"
	openDisc(t, e, "ideas", "Una idea", "la clave es "+secret, nil)
	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/convertir", url.Values{}), 303)
	description := func(kind string) (id, text string) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, `SELECT id::text, body FROM conv_comments WHERE subject_kind = $1 AND role = 'description'`, kind).Scan(&id, &text); err != nil {
			t.Fatal(err)
		}
		return id, text
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pool(t).Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	issue, copied := description("issue")
	expect(t, e.cpost(t, "/equipo/jig/comentarios/"+issue+"/editar", url.Values{"body": {copied + "\n\n" + added}}), 303)
	disc, _ := description("discussion")
	com := "/equipo/jig/comentarios/" + disc
	expect(t, e.cpost(t, com+"/editar", url.Values{"body": {"sin clave"}}), 303)

	// Lo que guardaba un respaldo de justo antes de eliminar.
	_, current := description("issue")
	versions := map[string]string{}
	rows, err := e.pool(t).Query(ctx, `SELECT id::text, body FROM conv_revisions WHERE body LIKE '%' || $1 || '%'`, secret)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, text string
		if err := rows.Scan(&id, &text); err != nil {
			t.Fatal(err)
		}
		versions[id] = text
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	found := versionForm.FindStringSubmatch(body(e.get(t, com+"/historial")))
	if found == nil {
		t.Fatal("falta el formulario de la versión")
	}
	expect(t, e.cpost(t, found[1], url.Values{"confirmar": {"si"}}), 303)
	_, after := description("issue")
	if strings.Contains(after, secret) || !strings.Contains(after, added) {
		t.Fatalf("al eliminar: %q", after)
	}

	exec(`UPDATE conv_comments SET body = $1 WHERE id = $2::uuid`, current, issue)
	for id, text := range versions {
		exec(`UPDATE conv_revisions SET body = $1, purged_at = NULL, purged_by = NULL, purged_by_id = NULL WHERE id::text = $2`, text, id)
	}
	exec(`DELETE FROM purged_log`)
	e.srv.Conversation().PurgeEnabled = true // la lista solo se aplica con la eliminación encendida
	if err := e.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	if _, got := description("issue"); got != after {
		t.Errorf("al volver a aplicar: %q, se esperaba %q", got, after)
	}
	var left int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_revisions WHERE body LIKE '%' || $1 || '%'`, secret).Scan(&left); err != nil || left != 0 {
		t.Errorf("quedan versiones con el texto: %d %v", left, err)
	}

	// Sobre el issue ya marcado se escribe otra clave, se quita y se elimina esa versión: una línea sin bytes de copia, que al
	// restaurar alcanza el texto aunque empiece por la marca.
	const later = "zzclaveposterior"
	edit := func(text string) {
		t.Helper()
		expect(t, e.cpost(t, "/equipo/jig/comentarios/"+issue+"/editar", url.Values{"body": {text}}), 303)
	}
	edit(after + " " + later)
	_, withKey := description("issue")
	edit(after)
	var version int64
	if err := e.pool(t).QueryRow(ctx, `SELECT id FROM conv_revisions WHERE body LIKE '%' || $1 || '%'`, later).Scan(&version); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/equipo/jig/comentarios/"+issue+"/versiones/"+strconv.FormatInt(version, 10)+"/borrar", url.Values{"confirmar": {"si"}}), 303)
	// El respaldo de cuando la clave era el texto vigente: aún no estaba la versión que se guardó al quitarla.
	exec(`UPDATE conv_comments SET body = $1 WHERE id = $2::uuid`, withKey, issue)
	exec(`DELETE FROM conv_revisions WHERE id = $1`, version)
	exec(`DELETE FROM purged_log`)
	if err := e.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	if _, got := description("issue"); strings.Contains(got, later) {
		t.Errorf("la clave posterior sigue: %q", got)
	}
}

// Lo eliminado para siempre no vuelve al restaurar un respaldo anterior: ni el de justo antes de eliminarlo ni uno en el que el
// texto todavía era el vigente. La lista no lleva el texto y, si se pierde, no se abre.
func TestLoEliminadoNoVuelveAlRestaurar(t *testing.T) {
	var dir string
	m := newModEnv(t, func(c *config.Config) { dir = c.DataDir })
	dora := segundaPersona(t, m)
	ctx := context.Background()
	const oldTitle, review, version = "zztituloviejo", "zzresumenrevision", "zzversionvieja"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := m.pool(t).Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	nowhere := func(when string) {
		t.Helper()
		for what, query := range map[string]string{
			"revisiones de jig": `SELECT count(*) FROM land_reviews WHERE body LIKE '%' || $1 || '%'`,
			"versiones":         `SELECT count(*) FROM conv_revisions WHERE body LIKE '%' || $1 || '%'`,
			"comentarios":       `SELECT count(*) FROM conv_comments WHERE body LIKE '%' || $1 || '%'`,
			"eventos":           `SELECT count(*) FROM conv_events WHERE data::text LIKE '%' || $1 || '%'`,
			"issues":            `SELECT count(*) FROM issues WHERE title LIKE '%' || $1 || '%'`,
		} {
			for _, secret := range []string{oldTitle, review, version} {
				var n int
				if err := m.pool(t).QueryRow(ctx, query, secret).Scan(&n); err != nil || n != 0 {
					t.Errorf("%s: %s en %s: %d %v", when, secret, what, n, err)
				}
			}
		}
	}

	// Un título, un resumen de revisión y una versión de un comentario, cada uno eliminado por quien lo escribió.
	expect(t, dora.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {oldTitle}, "body": {"cuerpo"}}), 303)
	expect(t, dora.cpost(t, "/equipo/jig/issues/1/titulo", url.Values{"titulo": {"asunto nuevo"}}), 303)
	page := expect(t, dora.get(t, "/equipo/jig/issues/1/titulos"), 200, oldTitle)
	cambio := regexp.MustCompile(`name="cambio" value="(\d+)"`).FindStringSubmatch(page)
	campo := regexp.MustCompile(`name="campo" value="(\w+)"`).FindStringSubmatch(page)
	if cambio == nil || campo == nil {
		t.Fatal("falta el formulario del título")
	}
	expect(t, dora.cpost(t, "/equipo/jig/issues/1/titulos/borrar", url.Values{"cambio": {cambio[1]}, "campo": {campo[1]}, "confirmar": {"si"}}), 303)

	expect(t, dora.cpost(t, "/equipo/jig/cambio/2/revision", url.Values{"estado": {"concern"}, "body": {review}}), 303)
	var reviewID string
	if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM land_reviews`).Scan(&reviewID); err != nil {
		t.Fatal(err)
	}
	expect(t, dora.cpost(t, "/equipo/jig/revision/"+reviewID+"/eliminar", url.Values{"campo": {"body"}, "confirmar": {"si"}}), 303)

	expect(t, dora.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {version}}), 303)
	found := comentarioID.FindStringSubmatch(body(dora.get(t, "/equipo/jig/issues/1")))
	if found == nil {
		t.Fatal("el issue no muestra el comentario")
	}
	comment := found[1]
	expect(t, dora.cpost(t, "/equipo/jig/comentarios/"+comment+"/editar", url.Values{"body": {"sin clave"}}), 303)
	form := versionForm.FindStringSubmatch(body(dora.get(t, "/equipo/jig/comentarios/"+comment+"/historial")))
	if form == nil {
		t.Fatal("falta el formulario de la versión")
	}
	expect(t, dora.cpost(t, form[1], url.Values{"confirmar": {"si"}}), 303)
	nowhere("al eliminar")

	list := filepath.Join(dir, purgados.FileName)
	written, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{oldTitle, review, version} {
		if strings.Contains(string(written), secret) {
			t.Errorf("la lista lleva el texto: %s", written)
		}
	}
	reapply := func() {
		t.Helper()
		m.srv.Conversation().PurgeEnabled = true // la lista solo se aplica con la eliminación encendida
		for range 2 {                            // repetirlo no hace nada
			if err := m.srv.ReapplyPurged(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}

	// El respaldo de justo antes de eliminar: el texto está en las versiones y en la historia.
	exec(`UPDATE conv_events SET data = (data - 'from_purged') || jsonb_build_object('from', $1::text) WHERE kind = 'renamed'`, oldTitle)
	exec(`UPDATE land_reviews SET body = $1, body_purged_at = NULL, body_purged_by = NULL, body_purged_by_id = NULL`, review)
	exec(`UPDATE conv_revisions SET body = $1, purged_at = NULL, purged_by = NULL, purged_by_id = NULL WHERE comment_id = $2::uuid`, version, comment)
	exec(`DELETE FROM purged_log`)
	reapply()
	nowhere("respaldo de antes de eliminar")

	// Un respaldo en el que todavía era el texto vigente.
	exec(`DELETE FROM conv_events WHERE kind = 'renamed'`)
	exec(`UPDATE issues SET title = $1`, oldTitle)
	exec(`DELETE FROM conv_revisions WHERE comment_id = $1::uuid`, comment)
	exec(`UPDATE conv_comments SET body = $1, edited_at = NULL, rev = 1 WHERE id = $2::uuid`, version, comment)
	exec(`DELETE FROM purged_log`)
	reapply()
	nowhere("respaldo anterior al cambio")
	var title string
	if err := m.pool(t).QueryRow(ctx, `SELECT title FROM issues WHERE number = 1`).Scan(&title); err != nil || title != purgados.TitlePlaceholder {
		t.Errorf("título vigente: %q %v", title, err)
	}

	// La lista perdida: no se abre. Se rehace desde la base.
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	if err := m.srv.ReapplyPurged(ctx); !errors.Is(err, purgados.ErrLost) {
		t.Fatalf("con la lista perdida: %v", err)
	}
	if n, _, err := purgados.In(dir).Rebuild(ctx, store.New(m.pool(t))); err != nil || n == 0 {
		t.Fatalf("rehacer: %d %v", n, err)
	}
	reapply()
}
