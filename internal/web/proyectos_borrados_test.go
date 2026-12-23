package web_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/config"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// Un proyecto borrado del todo que vuelve con un respaldo anterior queda cerrado al arrancar, sin borrar nada, hasta que quien
// administra lo confirma. Otro creado después con el mismo nombre no se toca, y el salvado se queda. Jig: onboarding,
// TestRestauradoEnJig.
func TestProyectoBorradoNoVuelveAlRestaurar(t *testing.T) {
	var dir string
	e := newEnv(t, func(c *config.Config) { dir = c.DataDir })
	e.login(t)
	e.withOnboarding(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	find := func(slug string) (store.Project, error) {
		return e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	}
	borrar := func(slug string) store.Project {
		t.Helper()
		if w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {slug}, "visibilidad": {"private"}}); w.Code != 303 {
			t.Fatalf("crear %s: %d", slug, w.Code)
		}
		e.sql(t, `UPDATE projects SET jigd_project_id = $2 WHERE slug = $1`, slug, "id-de-"+slug)
		p, err := find(slug)
		if err != nil {
			t.Fatal(err)
		}
		if w := e.cpost(t, "/equipo/"+slug+"/ajustes/borrar", url.Values{"confirmar": {slug}, "jig_id": {"id-de-" + slug}}); w.Code != 303 {
			t.Fatalf("borrar %s: %d", slug, w.Code)
		}
		if _, err := find(slug); err == nil {
			t.Fatalf("%s no se borró", slug)
		}
		return p
	}
	// El respaldo anterior: la fila con su identificador, sus archivos y la base sin la línea.
	restaurar := func(p store.Project) (archivo string) {
		t.Helper()
		e.sql(t, `INSERT INTO projects (id, org_id, slug, name, jigd_project, visibility, jigd_project_id) VALUES ($1, $2, $3, $3, $3, 'private', $4)`,
			p.ID, p.OrgID, p.Slug, "id-de-"+p.Slug)
		e.sql(t, `DELETE FROM purged_log`)
		archivo = filepath.Join(dir, "releases", p.ID.String(), "v1")
		if err := os.MkdirAll(filepath.Dir(archivo), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archivo, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
		return archivo
	}
	reaplicar := func() {
		t.Helper()
		for range 2 { // repetirlo no hace nada
			if err := e.srv.ReapplyPurged(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	existe := func(id uuid.UUID) (n int) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM projects WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	viejo := borrar("borrable")
	list := filepath.Join(dir, purgados.FileName)
	written, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	if line := " proyecto " + viejo.ID.String() + ":id-de-borrable;"; !strings.Contains(string(written), line) {
		t.Fatalf("falta %q en la lista: %s", line, written)
	}
	if strings.Contains(strings.ReplaceAll(string(written), "id-de-borrable", ""), "borrable") {
		t.Errorf("la lista lleva el nombre: %s", written)
	}

	const pagina = "/admin/borrados-restaurados"
	cerrado := func(p store.Project) (si bool) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, `SELECT restore_closed_at IS NOT NULL AND visibility = 'private' FROM projects WHERE id = $1`, p.ID).Scan(&si); err != nil {
			t.Fatal(err)
		}
		return si
	}

	archivo := restaurar(viejo)
	reaplicar()
	if _, err := os.Stat(archivo); existe(viejo.ID) != 1 || !cerrado(viejo) || err != nil {
		t.Fatalf("al arrancar: fila %d, archivo %v", existe(viejo.ID), err)
	}
	// Ni su dueño entra.
	if w := e.get(t, "/equipo/borrable/"); w.Code != 404 {
		t.Errorf("cerrado, pero se ve: %d", w.Code)
	}
	borrarIDs := url.Values{"id": {viejo.ID.String()}, "confirmar": {"si"}}
	if w := e.cpost(t, pagina+"/borrar", borrarIDs); w.Code != 404 || existe(viejo.ID) != 1 {
		t.Errorf("sin administrar la instalación: %d", w.Code)
	}
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	e.sql(t, `UPDATE sessions SET confirmed_at = now(), confirmed_method = 'recuperacion'`)
	expect(t, e.get(t, pagina), 200, "equipo/borrable")
	// Sin confirmar solo enseña cuáles son.
	expect(t, e.cpost(t, pagina+"/borrar", url.Values{"id": {viejo.ID.String()}}), 200, "equipo/borrable", "No se puede deshacer")
	if existe(viejo.ID) != 1 {
		t.Fatal("borró sin confirmar")
	}
	if w := e.cpost(t, pagina+"/borrar", borrarIDs); w.Code != 303 {
		t.Fatalf("confirmar: %d %s", w.Code, body(w))
	}
	if _, err := os.Stat(archivo); existe(viejo.ID) != 0 || !os.IsNotExist(err) {
		t.Errorf("confirmado: fila %d, archivo %v", existe(viejo.ID), err)
	}

	// Otro con el mismo nombre, creado después, no se toca.
	if w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"borrable"}, "visibilidad": {"private"}}); w.Code != 303 {
		t.Fatalf("recrear: %d", w.Code)
	}
	nuevo, err := find("borrable")
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `DELETE FROM purged_log`)
	reaplicar()
	if existe(nuevo.ID) != 1 {
		t.Error("se borró el proyecto nuevo con el mismo nombre")
	}

	// Salvado desde la página: se abre, sigue privado y queda apuntado quién.
	otro := borrar("rescatado")
	restaurar(otro)
	reaplicar()
	if w := e.cpost(t, pagina+"/salvar", url.Values{"id": {otro.ID.String()}}); w.Code != 303 {
		t.Fatalf("salvar: %d %s", w.Code, body(w))
	}
	reaplicar()
	if existe(otro.ID) != 1 || cerrado(otro) {
		t.Error("el salvado desde la página sigue cerrado o se borró")
	}

	// Salvado al restaurar (la línea que escribe restore.sh): se queda y queda apuntado quién.
	salvado := borrar("salvado")
	f, err := os.OpenFile(list, os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("2030-01-01T00:00:00Z proyecto-salvado " + salvado.ID.String() + ":20300101000000:ana;\n")
	if cerr := f.Close(); err != nil || cerr != nil {
		t.Fatal(err, cerr)
	}
	archivo = restaurar(salvado)
	reaplicar()
	if _, err := os.Stat(archivo); existe(salvado.ID) != 1 || cerrado(salvado) || err != nil {
		t.Errorf("el salvado: fila %d, archivo %v", existe(salvado.ID), err)
	}
	var por string
	if err := e.pool(t).QueryRow(ctx, `SELECT detail->>'salvado_por' FROM audit_events WHERE action = 'project.restore.kept' AND resource_id IN ($1, 'salvado') LIMIT 1`, salvado.ID.String()).Scan(&por); err != nil || por != "ana" {
		t.Errorf("quién lo salvó: %q %v", por, err)
	}
}
