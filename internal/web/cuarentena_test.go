package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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

// listed escribe la lista de lo eliminado de dir como la encuentra una restauración: con esas líneas y sin nada en purged_log.
func listed(t *testing.T, dir string, entries ...purgados.Entry) {
	t.Helper()
	text := ""
	for _, e := range entries {
		text += e.Line() + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, purgados.FileName), []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestCuentaDadaDeBajaQueVuelveNoEntra(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	carla := mustUser(t, w.env, "carla")
	token := w.as(w.carla).newToken(t, "leer", "user.read")
	api := func() int {
		r := httptest.NewRequest(http.MethodGet, origin+"/api/v1/user", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		w.h.ServeHTTP(res, r)
		return res.Code
	}
	expect(t, w.as(w.carla).get(t, "/ajustes/perfil"), http.StatusOK)
	if got := api(); got == http.StatusUnauthorized {
		t.Fatalf("antes de nada el token ya no vale: %d", got)
	}

	// Lo que enseña su perfil, y un correo que esperaba en la cola.
	w.sql(t, `UPDATE users SET bio = 'zzbiografia', company = 'zzempresa', display_name = 'zzNombre' WHERE handle = 'carla'`)
	w.sql(t, `INSERT INTO profile_status (user_id, message) VALUES ($1, 'zzestado')`, carla.ID)
	w.sql(t, `INSERT INTO security_mails (user_id, address, subject, body, href) VALUES ($1, 'carla@example.com', 'aviso', 'cuerpo', '/ajustes')`, carla.ID)
	visit := func(path string) int {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		res := httptest.NewRecorder()
		w.h.ServeHTTP(res, r)
		return res.Code
	}
	public := []string{"/u/carla", "/u/carla.atom", "/u/carla/tarjeta.png", "/u/carla/listas", "/api/v1/users/carla"}
	for _, path := range public {
		if got := visit(path); got != http.StatusOK {
			t.Fatalf("antes de nada %s: %d", path, got)
		}
	}
	queued := func() int {
		t.Helper()
		rows, err := w.q.ListPendingSecurityMails(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range rows {
			if m.Handle == "carla" {
				n++
			}
		}
		return n
	}
	if queued() == 0 {
		t.Fatal("la prueba no dejó ningún correo en la cola")
	}

	listed(t, dir, purgados.NewRow(purgados.Account, uuid.Nil, carla.ID))
	start := func(purge bool) {
		t.Helper()
		w.srv.Conversation().PurgeEnabled = purge
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, purge := range []bool{false, true} { // con la purga encendida tampoco se borra sola
		start(purge)
		if got := w.as(w.carla).get(t, "/ajustes/perfil").Code; got == http.StatusOK {
			t.Errorf("purga %v: su sesión sigue valiendo", purge)
		}
		if got := api(); got != http.StatusUnauthorized {
			t.Errorf("purga %v: su token sigue valiendo: %d", purge, got)
		}
		if _, err := w.q.LockActiveUser(ctx, carla.ID); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("purga %v: puede abrir sesión: %v", purge, err)
		}
		if n := w.count(t, `SELECT count(*) FROM users WHERE handle = 'carla' AND disabled_at IS NULL AND deleted_at IS NULL AND quarantined_at IS NOT NULL`); n != 1 {
			t.Errorf("purga %v: la fila no quedó apartada y entera", purge)
		}
		if n := w.count(t, `SELECT count(*) FROM purged_log`); n != 0 {
			t.Errorf("purga %v: se dio por hecha", purge)
		}
	}
	expect(t, w.as(w.ana).get(t, "/ajustes/perfil"), http.StatusOK) // solo la anotada

	// Para los demás no existe, tampoco para quien administra, y no queda nada de su perfil.
	for _, path := range public {
		if got := visit(path); got != http.StatusNotFound {
			t.Errorf("apartada, %s: %d", path, got)
		}
	}
	w.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	expect(t, w.as(w.ana).get(t, "/u/carla"), http.StatusNotFound)
	w.sql(t, `UPDATE users SET is_instance_admin = false WHERE handle = 'ana'`)
	for _, mark := range []string{"zzbiografia", "zzempresa", "zzNombre", "zzestado"} {
		if found := columnsWith(t, w, mark); len(found) != 0 {
			t.Errorf("%s sigue en %v", mark, found)
		}
	}
	if n := queued(); n != 0 {
		t.Errorf("siguen en cola %d correos suyos", n)
	}

	// Reversible: sin la línea, la cuenta vuelve a estar como estaba.
	listed(t, dir)
	start(false)
	expect(t, w.as(w.carla).get(t, "/ajustes/perfil"), http.StatusOK)
	expect(t, w.as(w.ana).get(t, "/u/carla"), http.StatusOK, "zzbiografia", "zzNombre")
	if queued() == 0 {
		t.Error("soltada, su correo no volvió a la cola")
	}
}

func TestLoEliminadoQueVuelveNoSeSirve(t *testing.T) {
	var dir string
	w := newWikiEnv(t, conImagenes, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	w.as(w.ana)
	img, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {md}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"zzcomentarioanotado"}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = 'zzcomentarioanotado'`))
	image := issuesDeJig + "/-/imagen/" + img
	expect(t, w.upload(t, photo(t)), http.StatusSeeOther)
	wikiImage := w.text(t, `SELECT id::text FROM wiki_images`)
	wikiPath := wikiBase + "/-/imagen/" + wikiImage
	start := func() {
		t.Helper()
		if err := w.srv.ReapplyPurged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	w.ve(t, image, w.ana, http.StatusOK)
	w.ve(t, wikiPath, w.ana, http.StatusOK)

	// Las imágenes se apartan solas: el proyecto sigue.
	listed(t, dir, purgados.NewRow(purgados.Image, w.project.ID, uuid.MustParse(img)), purgados.NewRow(purgados.Image, w.project.ID, uuid.MustParse(wikiImage)))
	start()
	w.ve(t, wikiPath, w.ana, http.StatusNotFound)
	w.ve(t, image, w.ana, http.StatusNotFound)
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusOK)

	// Un título (sus copias no se apartan una a una) cierra el proyecto entero, también para su dueña.
	listed(t, dir, purgados.Entry{At: time.Now().UTC().Truncate(time.Second), Kind: purgados.IssueTitle, Project: w.project.ID, Number: 1,
		From: time.Unix(0, 0), To: purgados.StillCurrent()})
	start()
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusNotFound)
	w.ve(t, issuesDeJig+"/1", nil, http.StatusNotFound)

	// Un comentario se aparta él solo.
	listed(t, dir, purgados.NewRow(purgados.Comment, w.project.ID, comment))
	start()
	if res := w.as(w.ana).get(t, issuesDeJig+"/1"); res.Code != http.StatusOK || strings.Contains(res.Body.String(), "zzcomentarioanotado") {
		t.Errorf("el comentario apartado: %d", res.Code)
	}
	w.ve(t, wikiPath, w.ana, http.StatusOK) // lo que dejó de estar en la lista se suelta

	// Quien administra lo ve y lo vuelve a eliminar, confirmándolo.
	w.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	w.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'recuperacion'`)
	const screen = "/admin/borrados-restaurados"
	expect(t, w.as(w.ana).get(t, screen), http.StatusOK, "Eliminado que ha vuelto", "equipo/jig")
	b, err := os.ReadFile(filepath.Join(dir, purgados.FileName))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(b))
	expect(t, w.cpost(t, screen+"/cuarentena", url.Values{"linea": {line}}), http.StatusOK, "No se puede deshacer")
	if w.count(t, `SELECT count(*) FROM quarantine_stash WHERE original = 'zzcomentarioanotado'`) != 1 {
		t.Fatal("borró sin confirmar")
	}
	expect(t, w.cpost(t, screen+"/cuarentena", url.Values{"linea": {line}, "confirmar": {"si"}}), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE body = 'zzcomentarioanotado'`) != 0 {
		t.Error("confirmado y sigue el texto")
	}
	if w.count(t, `SELECT count(*) FROM quarantine_stash`) != 0 {
		t.Error("confirmado y sigue guardado")
	}
	w.ve(t, issuesDeJig+"/1", nil, http.StatusOK)
}

// La lista puede traer líneas de cuando había fragmentos: se entienden, se dan por atendidas y no se avisa de ellas.
func TestLasLineasDeFragmentosSeDanPorAtendidas(t *testing.T) {
	var dir string
	w := newWikiEnv(t, func(c *config.Config) { dir = c.DataDir })
	old := purgados.Entry{At: time.Now().UTC().Truncate(time.Second), ID: uuid.New()}
	var lines []purgados.Entry
	for _, kind := range []purgados.Kind{purgados.RetiredSnippet, purgados.RetiredSnippetVersion, purgados.RetiredSnippetComment} {
		old.Kind, old.Number = kind, 1
		lines = append(lines, old)
	}
	listed(t, dir, lines...)
	for range 2 {
		if err := w.srv.ReapplyPurged(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM purged_log`); n != len(lines) {
		t.Errorf("líneas dadas por atendidas: %d de %d", n, len(lines))
	}
	if n := w.count(t, `SELECT count(*) FROM instance_settings WHERE key = 'purga.sin_aplicar' AND value <> ''`); n != 0 {
		t.Error("se avisa de líneas que ya no hay que aplicar")
	}
}
