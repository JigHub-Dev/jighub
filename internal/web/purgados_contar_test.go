package web_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/config"
	"jighub/internal/purgados"
)

// snapshot es cada tabla de la base y cada archivo de dir, resumidos por su contenido. Deja fuera lo único que puede escribir
// el aviso de lo que está sin aplicar: su ajuste y los correos de seguridad. De las tablas de last solo resume las filas hasta
// ese id: las que aparezcan después las mira quien llama.
func snapshot(t *testing.T, w *wikiEnv, dir string, last map[string]int) map[string]string {
	t.Helper()
	ctx := context.Background()
	rows, err := w.pl.Query(ctx, `SELECT table_name::text FROM information_schema.tables WHERE table_type = 'BASE TABLE' AND table_schema = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, name := range tables {
		if name == "security_mails" {
			continue
		}
		where := ""
		if name == "instance_settings" {
			where = ` WHERE key <> 'purga.sin_aplicar'`
		}
		if id, ok := last[name]; ok {
			where = fmt.Sprintf(` WHERE id <= %d`, id)
		}
		// La marca de cuarentena es lo único que puede cambiar en una fila. En la cola de lo que jig tiene que cerrar, además,
		// si el apunte es un cierre de verdad y su versión, y en el orden de la galería si el proyecto se enseña (lo saca la
		// base de esa marca): la prueba los exige aparte.
		row := `(to_jsonb(fila) - 'quarantined_at')::text`
		if name == "jig_pending_closes" {
			row = `(to_jsonb(fila) - 'confirm_only' - 'version')::text`
		}
		if name == "gallery_order" {
			row = `(to_jsonb(fila) - 'listed')::text`
		}
		out["tabla "+name] = w.text(t, `SELECT count(*)::text || ' ' || coalesce(md5(string_agg(`+row+`, E'\n' ORDER BY `+row+`)), '') FROM `+
			pgx.Identifier{name}.Sanitize()+` fila`+where)
	}
	if len(out) < 50 {
		t.Fatalf("solo %d tablas: la comparación no está mirando la base", len(out))
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out["archivo "+path] = fmt.Sprintf("%x", sha256.Sum256(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Con JIGHUB_PURGA=contar, arrancar con cosas anotadas y sin aplicar no borra ni una fila ni un archivo: las aparta (y manda
// a jig lo que pide apartar un proyecto) y avisa, una vez. Con la purga encendida se elimina lo anotado y nada más.
func TestConContarArrancarNoBorraNada(t *testing.T) {
	var dir string
	w := newWikiEnv(t, conImagenes, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	w.as(w.ana)
	w.sql(t, `UPDATE users SET is_instance_admin = true, email = 'admin@example.com' WHERE handle = 'ana'`)

	img, mdImg := w.subida(t)
	otraImg, mdOtra := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"zztituloqueda"}, "body": {mdImg + "\n" + mdOtra}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"zzanotado"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	for _, text := range []string{"zzcomentarioanotado", "zzcomentarioqueda"} {
		expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {text}}), http.StatusSeeOther)
	}
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = 'zzcomentarioanotado'`))

	// Lo que deja una restauración: la lista, que va fuera, dice que esto se eliminó; la base lo tiene y purged_log no.
	list := ""
	for _, e := range []purgados.Entry{
		purgados.NewRow(purgados.Comment, w.project.ID, comment),
		purgados.NewRow(purgados.Image, w.project.ID, uuid.MustParse(img)),
		{At: time.Now().UTC().Truncate(time.Second), Kind: purgados.IssueTitle, Project: w.project.ID, Number: 2, From: time.Unix(0, 0), To: purgados.StillCurrent()},
	} {
		list += e.Line() + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, purgados.FileName), []byte(list), 0o640); err != nil {
		t.Fatal(err)
	}

	// Apartar o soltar un proyecto público manda además a jig cortar lo firmado y congelarlo: filas nuevas en las dos colas de
	// órdenes. Las que ya estaban entran en la comparación; las nuevas se exigen una a una.
	last := map[string]int{
		"jigd_cortes": w.count(t, `SELECT coalesce(max(id), 0) FROM jigd_cortes`),
		"river_job":   w.count(t, `SELECT coalesce(max(id), 0) FROM river_job`),
	}
	orders := func() string {
		return w.text(t, `SELECT coalesce(string_agg(o, E'\n' ORDER BY o COLLATE "C"), '') FROM (
			SELECT concat_ws(' ', 'corte', 'jigd=' || jigd, 'sub=' || sub, 'equipo=' || equipo, 'organizacion=' || organizacion,
				'todos=' || todos, 'solo_agentes=' || solo_agentes) AS o FROM jigd_cortes WHERE id > $1
			UNION ALL SELECT concat_ws(' ', 'trabajo', kind, queue, args::text) FROM river_job WHERE id > $2) x`,
			last["jigd_cortes"], last["river_job"])
	}
	cut := func(todos bool) string {
		return fmt.Sprintf("corte jigd=%s todos=%t solo_agentes=false", w.project.JigdProject, todos)
	}
	freeze := fmt.Sprintf(`trabajo jigd_quarantine cortes {"project_id": "%s"}`, w.project.ID)
	send := `trabajo jigd_revoke cortes {}`

	found := func() int {
		return w.count(t, `SELECT count(*) FROM issue_search WHERE doc LIKE '%zzcomentarioanotado%'`)
	}
	before := snapshot(t, w, dir, last)
	for range 2 { // dos arranques
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Apartar un comentario mueve su texto y sus copias a quarantine_stash: ninguna fila se va, y al soltar la línea todo es
	// igual que antes. El texto de búsqueda lo sigue: apartado no se encuentra.
	if n := found(); n != 0 {
		t.Errorf("el comentario apartado se sigue encontrando: %d", n)
	}
	moved := map[string]bool{}
	for _, name := range []string{"conv_comments", "conv_revisions", "conv_notices", "notifications", "events", "webhook_deliveries", "issue_search"} {
		moved["tabla "+name] = true
	}
	rowsOf := func(v string) string { n, _, _ := strings.Cut(v, " "); return n }
	after := snapshot(t, w, dir, last)
	for what, was := range before {
		switch {
		case what == "tabla quarantine_stash":
		case moved[what]:
			if rowsOf(after[what]) != rowsOf(was) {
				t.Errorf("con contar faltan o sobran filas en %s: %s → %s", what, was, after[what])
			}
		case after[what] != was:
			t.Errorf("con contar cambió %s: %s → %s", what, was, after[what])
		}
	}
	if len(after) != len(before) {
		t.Errorf("con contar aparecieron o faltan tablas o archivos: %d → %d", len(before), len(after))
	}
	listed := func() int {
		return w.count(t, `SELECT count(*) FROM gallery_order WHERE project_id = $1 AND listed`, w.project.ID)
	}
	if n := listed(); n != 0 {
		t.Errorf("el proyecto apartado sigue en la galería: %d", n)
	}
	// Apartar un proyecto público lo cierra también en jig: el apunte que lo pide se escribe contando, o lo eliminado que
	// volvió se seguiría leyendo por jig sin cuenta. No borra nada y al soltar jig vuelve a lo que diga el proyecto.
	if n := w.count(t, `SELECT count(*) FROM jig_pending_closes WHERE jigd_project = $1 AND NOT confirm_only`, w.project.JigdProject); n != 1 {
		t.Errorf("cierres apuntados para jig con el proyecto apartado: %d, se esperaba 1", n)
	}
	// Una vez, aunque haya habido dos arranques.
	if got, want := orders(), strings.Join([]string{cut(false), cut(true), freeze, send}, "\n"); got != want {
		t.Errorf("órdenes para jig con el proyecto apartado:\n%s\nse esperaba:\n%s", got, want)
	}
	notice := w.text(t, `SELECT value FROM instance_settings WHERE key = 'purga.sin_aplicar'`)
	for _, want := range []string{"comentario: 1", "imagen: 1", "titulo-issue: 1"} {
		if !strings.Contains(notice, want) {
			t.Errorf("el aviso no cuenta %q: %q", want, notice)
		}
	}
	for _, secret := range []string{comment.String(), img, "zz"} {
		if strings.Contains(notice, secret) {
			t.Errorf("el aviso lleva %q: %q", secret, notice)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM security_mails WHERE subject LIKE '%sin aplicar%'`); n != 1 {
		t.Errorf("correos a la administración tras dos arranques: %d, se esperaba 1", n)
	}

	for table, want := range map[string]int{"projects": 1, "issue_images": 1, "users": 0} {
		if n := w.count(t, `SELECT count(*) FROM `+table+` WHERE quarantined_at IS NOT NULL`); n != want {
			t.Errorf("en cuarentena en %s: %d, se esperaba %d", table, n, want)
		}
	}

	writeList := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, purgados.FileName), []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	writeList("")
	if n := found(); n != 1 {
		t.Errorf("al soltar, el comentario se encuentra %d veces, se esperaba 1", n)
	}
	if n := listed(); n != 1 {
		t.Errorf("al soltar, el proyecto está %d veces en la galería, se esperaba 1", n)
	}
	released := snapshot(t, w, dir, last)
	for what, was := range before {
		if !strings.HasPrefix(what, "archivo ") && released[what] != was {
			t.Errorf("al soltar no volvió igual %s: %s → %s", what, was, released[what])
		}
	}
	// Soltar añade descongelarlo y, como el cierre apuntado sigue sin atender, otro corte.
	if got, want := orders(), strings.Join([]string{cut(false), cut(false), cut(true), freeze, freeze, send, send}, "\n"); got != want {
		t.Errorf("órdenes para jig al soltar:\n%s\nse esperaba:\n%s", got, want)
	}
	writeList(list)
	// Con la purga encendida: lo anotado, y solo eso.
	w.srv.Conversation().PurgeEnabled = true
	if err := w.srv.ReapplyPurged(ctx); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		query string
		want  int
	}{
		"el comentario anotado":   {`SELECT count(*) FROM conv_comments WHERE body = 'zzcomentarioanotado'`, 0},
		"el otro comentario":      {`SELECT count(*) FROM conv_comments WHERE body = 'zzcomentarioqueda' AND deleted_at IS NULL`, 1},
		"el título anotado":       {`SELECT count(*) FROM issues WHERE title = 'zzanotado'`, 0},
		"el otro título":          {`SELECT count(*) FROM issues WHERE title = 'zztituloqueda'`, 1},
		"las líneas ya aplicadas": {`SELECT count(*) FROM purged_log`, 3},
		"el aviso, que se retira": {`SELECT count(*) FROM instance_settings WHERE key = 'purga.sin_aplicar' AND value <> ''`, 0},
		"las imágenes que quedan": {`SELECT count(*) FROM issue_images`, 1},
	} {
		if n := w.count(t, c.query); n != c.want {
			t.Errorf("%s: %d, se esperaba %d", what, n, c.want)
		}
	}
	for _, table := range []string{"projects", "issue_images"} {
		if n := w.count(t, `SELECT count(*) FROM `+table+` WHERE quarantined_at IS NOT NULL`); n != 0 {
			t.Errorf("%s sigue en cuarentena después de eliminar", table)
		}
	}
	if w.count(t, `SELECT count(*) FROM issue_images WHERE id::text = $1`, otraImg) != 1 {
		t.Error("se quitó una imagen que no estaba anotada")
	}
}
