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

	// Reversible: sin la línea, la cuenta vuelve a estar como estaba.
	listed(t, dir)
	start(false)
	expect(t, w.as(w.carla).get(t, "/ajustes/perfil"), http.StatusOK)
}

func TestLoEliminadoQueVuelveNoSeSirve(t *testing.T) {
	var dir string
	w := newWikiEnv(t, conImagenes, func(c *config.Config) { dir = c.DataDir })
	ctx := context.Background()
	w.as(w.ana)
	img, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {md}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"zzcomentarioanotado"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, "/fragmentos", url.Values{"descripcion": {"zzfragmento"}, "visibilidad": {"publico"}, "nombre": {"a.txt"}, "contenido": {"x"}}), http.StatusSeeOther)
	comment := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE body = 'zzcomentarioanotado'`))
	snippet := uuid.MustParse(w.text(t, `SELECT id::text FROM snippets`))
	page := "/fragmentos/" + w.text(t, `SELECT key FROM snippets`)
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
	w.ve(t, page, nil, http.StatusOK)
	w.ve(t, wikiPath, w.ana, http.StatusOK)

	// La imagen y el fragmento se apartan solos: el proyecto sigue.
	listed(t, dir, purgados.NewRow(purgados.Image, w.project.ID, uuid.MustParse(img)), purgados.NewRow(purgados.Snippet, uuid.Nil, snippet),
		purgados.NewRow(purgados.Image, w.project.ID, uuid.MustParse(wikiImage)))
	start()
	w.ve(t, wikiPath, w.ana, http.StatusNotFound)
	w.ve(t, image, w.ana, http.StatusNotFound)
	w.ve(t, page, nil, http.StatusNotFound)
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusOK)

	// Un texto cierra el proyecto entero, también para su dueña.
	listed(t, dir, purgados.NewRow(purgados.Comment, w.project.ID, comment))
	start()
	w.ve(t, issuesDeJig+"/1", w.ana, http.StatusNotFound)
	w.ve(t, issuesDeJig+"/1", nil, http.StatusNotFound)
	w.ve(t, page, nil, http.StatusOK) // lo que dejó de estar en la lista se suelta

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
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE body = 'zzcomentarioanotado'`) != 1 {
		t.Fatal("borró sin confirmar")
	}
	expect(t, w.cpost(t, screen+"/cuarentena", url.Values{"linea": {line}, "confirmar": {"si"}}), http.StatusSeeOther)
	if w.count(t, `SELECT count(*) FROM conv_comments WHERE body = 'zzcomentarioanotado'`) != 0 {
		t.Error("confirmado y sigue el texto")
	}
	w.ve(t, issuesDeJig+"/1", nil, http.StatusOK)
}
