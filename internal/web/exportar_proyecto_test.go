package web_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jobs"
)

const expBase = "/equipo/jig/ajustes/exportar"

// exportEnv es el proyecto con el jig falso de las descargas, la cola puesta (sin arrancar: la prueba corre el trabajo a mano)
// y su dueña con la identidad recién confirmada.
func exportEnv(t *testing.T) *env {
	t.Helper()
	e, _ := newDlEnv(t)
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithProjectExports(e.srv.ProjectExports()))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	e.sessionFor(t, mustUser(t, e, "ana").ID)
	return e
}

func (e *env) pedirExportacion(t *testing.T) string {
	t.Helper()
	if w := e.post(t, expBase, url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir: %d %s", w.Code, body(w))
	}
	id := e.lastID(t, "project_exports")
	if id == "" {
		t.Fatal("no se anotó la exportación")
	}
	if err := e.srv.ProjectExports().Run(context.Background(), uuid.MustParse(id)); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) estadoDeExportacion(t *testing.T, id string) string {
	t.Helper()
	var state string
	if err := e.pl.QueryRow(context.Background(), `SELECT state FROM project_exports WHERE id = $1`, id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func (e *env) bajarExportacion(t *testing.T, id string) map[string]string {
	t.Helper()
	w := e.get(t, expBase+"/run/"+id)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("descargar: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	raw, err := io.ReadAll(w.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
		if strings.HasPrefix(f.Name, "/") || strings.Contains("/"+f.Name+"/", "/../") {
			t.Errorf("nombre que se sale: %q", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			t.Errorf("enlace simbólico en el zip: %q", f.Name)
		}
		out[f.Name] = string(b)
	}
	return out
}

func TestExportarProyectoLoQueVaYLoQueNo(t *testing.T) {
	e := exportEnv(t)
	ana := mustUser(t, e, "ana")
	beto := e.addUser(t, "beto", "owner", false)
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Falla al entrar"}, "body": {"texto-del-issue"}, "plantilla": {"-"}, "tipo": {"issue"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir el issue: %d %s", w.Code, body(w))
	}
	e.sql(t, `UPDATE users SET email = 'ana@correo-privado.test' WHERE id = $1`, ana.ID)
	e.sql(t, `INSERT INTO account_emails (email, user_id) VALUES ('ana@correo-privado.test', $1)`, ana.ID)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT id, 'issue', '1', 'user', 'beto', 'texto-oculto-del-issue' FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'spam', 'ana' FROM conv_comments WHERE body = 'texto-oculto-del-issue'`)

	e.sql(t, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
		SELECT id, 1, 'Una propuesta', 1, 'user', $1, 'ana' FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT id, 'proposal', '1', 'user', 'beto', 'comentario-visible' FROM projects WHERE slug = 'jig'`)
	// Un borrador de revisión sin enviar de otra persona.
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body, anchor_path, anchor_side, anchor_line, pending_by)
		SELECT id, 'proposal', '1', 'user', 'beto', 'borrador-sin-enviar', 'README.md', 'new', 1, $1 FROM projects WHERE slug = 'jig'`, beto.ID)

	for _, v := range []struct {
		tag, state, notes, by string
		id                    uuid.UUID
	}{
		{"v1", "published", "notas-publicadas", "ana", ana.ID},
		{"v2", "draft", "borrador-de-beto", "beto", beto.ID},
	} {
		e.sql(t, `INSERT INTO releases (project_id, tag, tx, title, notes_md, state, created_by, created_by_id)
			SELECT id, $1, 1, $1, $2, $3, $4, $5 FROM projects WHERE slug = 'jig'`, v.tag, v.notes, v.state, v.by, v.id)
	}
	e.sql(t, `INSERT INTO webhooks (org_id, name, url, secret_sealed, created_by)
		SELECT id, 'aviso', 'https://webhook-privado.test/h', '\x01', $1 FROM organizations WHERE slug = 'equipo'`, ana.ID)
	e.sql(t, `INSERT INTO security_reports (project_id, reporter_name, title, body)
		SELECT id, 'eva', 'fallo-sin-publicar', 'detalle-del-fallo' FROM projects WHERE slug = 'jig'`)

	// La historia del código no va, y se dice con su orden antes de pedir el archivo.
	var jigName string
	if err := e.pl.QueryRow(context.Background(), `SELECT jigd_project FROM projects WHERE slug = 'jig'`).Scan(&jigName); err != nil {
		t.Fatal(err)
	}
	command := "jig git export --project " + jigName + " jig-git"
	expect(t, e.get(t, expBase), 200, "Preparar el archivo", "La historia del código no va", command)
	id := e.pedirExportacion(t)
	if got := e.estadoDeExportacion(t, id); got != "ready" {
		t.Fatalf("estado: %s", got)
	}
	expect(t, e.get(t, expBase), 200, "Descargar")
	files := e.bajarExportacion(t, id)

	for _, name := range []string{"LEEME.md", "indice.json", "codigo/README.md", "codigo/src/main.go", "codigo/ñandú/árbol.txt",
		"issues/manifest.json", "issues/comentarios.jsonl", "propuestas/1/propuesta.json", "propuestas/1/comentarios.jsonl", "versiones/v1.json", "versiones/v1.md"} {
		if _, ok := files[name]; !ok {
			t.Errorf("falta %s", name)
		}
	}
	if files["codigo/enlace"] != "README.md" {
		t.Errorf("el enlace va como texto con su destino: %q", files["codigo/enlace"])
	}
	all := strings.Builder{}
	for name, content := range files {
		all.WriteString(name + "\n" + content + "\n")
	}
	for _, want := range []string{"texto-del-issue", "comentario-visible", "notas-publicadas"} {
		if !strings.Contains(all.String(), want) {
			t.Errorf("debería ir %q", want)
		}
	}
	for _, no := range []string{"texto-oculto-del-issue", "borrador-sin-enviar", "borrador-de-beto", "correo-privado", "webhook-privado", "fallo-sin-publicar", "detalle-del-fallo"} {
		if strings.Contains(all.String(), no) {
			t.Errorf("no puede ir %q", no)
		}
	}
	for _, said := range []string{"ocultos por moderación", "Borradores de versión de otras personas", "avisos de seguridad", "[export] private"} {
		if !strings.Contains(files["LEEME.md"], said) {
			t.Errorf("el índice no dice %q:\n%s", said, files["LEEME.md"])
		}
	}
	for _, said := range []string{"## La historia del código no va", "\n" + command + "\n"} {
		if !strings.Contains(files["LEEME.md"], said) {
			t.Errorf("el índice no dice %q:\n%s", said, files["LEEME.md"])
		}
	}
	var index struct {
		History struct {
			Included bool   `json:"incluida"`
			Command  string `json:"orden"`
		} `json:"historia_del_codigo"`
	}
	if err := json.Unmarshal([]byte(files["indice.json"]), &index); err != nil {
		t.Fatal(err)
	}
	if index.History.Included || index.History.Command != command {
		t.Errorf("indice.json: %+v", index.History)
	}
	for _, action := range []string{"project.export.requested", "project.export.ready", "project.export.downloaded"} {
		var n int
		if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = $1`, action).Scan(&n); err != nil || n == 0 {
			t.Errorf("sin auditar %s: %d %v", action, n, err)
		}
	}
}

func TestExportarProyectoSoloSuDueno(t *testing.T) {
	e := exportEnv(t)
	// Con un segundo factor: a una cuenta sin nada con qué demostrar quién es no hay qué pedirle que confirme.
	e.activarTOTP(t)
	owner := e.cookie
	id := e.pedirExportacion(t)

	// Quien mantiene o lee no llega, ni por la página ni con el identificador.
	for handle, role := range map[string]string{"carla": "maintainer", "dani": "reader"} {
		e.addUser(t, handle, role, false)
		e.cookie = e.loginAs(t, handle)
		for _, path := range []string{expBase, expBase + "/estado", expBase + "/run/" + id} {
			if w := e.get(t, path); w.Code == http.StatusOK {
				t.Errorf("%s (%s) entra en %s", handle, role, path)
			}
		}
		if w := e.post(t, expBase, url.Values{}, nil); w.Code == http.StatusSeeOther && w.Header().Get("Location") == expBase {
			t.Errorf("%s (%s) pide una exportación", handle, role)
		}
	}
	// Sin sesión tampoco: el enlace no vale por sí solo.
	e.cookie = nil
	if w := e.get(t, expBase+"/run/"+id); w.Code == http.StatusOK {
		t.Errorf("sin sesión se descarga: %d", w.Code)
	}
	// Otro dueño no descarga lo que pidió esta.
	e.addUser(t, "beto", "owner", false)
	e.cookie = e.loginAs(t, "beto")
	if w := e.get(t, expBase+"/run/"+id); w.Code != http.StatusNotFound {
		t.Errorf("otro dueño: %d", w.Code)
	}
	// Una sesión sin confirmar la identidad no pide ni descarga.
	e.cookie = e.sesionSinConfirmar(t, "ana")
	for _, path := range []string{expBase, expBase + "/estado", expBase + "/run/" + id} {
		if w := e.get(t, path); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/ajustes/confirmar") {
			t.Errorf("sin confirmar, %s: %d %s", path, w.Code, w.Header().Get("Location"))
		}
	}
	var before, after int
	_ = e.pl.QueryRow(context.Background(), `SELECT count(*) FROM project_exports`).Scan(&before)
	e.post(t, expBase, url.Values{}, nil)
	_ = e.pl.QueryRow(context.Background(), `SELECT count(*) FROM project_exports`).Scan(&after)
	if before != after {
		t.Error("sin confirmar se anotó un pedido")
	}
	// El permiso se vuelve a mirar al descargar: quien deja de ser dueña ya no descarga lo que pidió.
	e.cookie = owner
	e.sql(t, `UPDATE org_members SET role = 'maintainer' WHERE user_id = $1`, mustUser(t, e, "ana").ID)
	if w := e.get(t, expBase+"/run/"+id); w.Code == http.StatusOK {
		t.Errorf("sin ser ya dueña descarga: %d", w.Code)
	}
}

func TestExportarProyectoCaducaYSeBorra(t *testing.T) {
	ctx := context.Background()
	e := exportEnv(t)
	svc := e.srv.ProjectExports()
	file := func(id string) string { return filepath.Join(svc.Dir, "exportaciones", "proyecto", id+".zip") }
	exists := func(id string) bool { _, err := os.Stat(file(id)); return err == nil }

	// Ocultar algo caduca el archivo ya preparado.
	e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT id, 'proposal', '1', 'user', 'ana', 'algo' FROM projects WHERE slug = 'jig'`)
	first := e.pedirExportacion(t)
	e.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'spam', 'ana' FROM conv_comments WHERE body = 'algo'`)
	if got := e.estadoDeExportacion(t, first); got != "expired" {
		t.Errorf("tras ocultar: %s", got)
	}
	if err := svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if exists(first) {
		t.Error("el barrido dejó el archivo caducado")
	}

	// A las 24 horas vence.
	second := e.pedirExportacion(t)
	e.sql(t, `UPDATE project_exports SET expires_at = now() - interval '1 second' WHERE id = $1`, second)
	if w := e.get(t, expBase+"/run/"+second); w.Code == http.StatusOK {
		t.Errorf("descarga algo vencido: %d", w.Code)
	}
	if err := svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if exists(second) {
		t.Error("el barrido dejó el archivo vencido")
	}

	// Al borrar el proyecto, la fila cae con él y el barrido se lleva el archivo.
	third := e.pedirExportacion(t)
	if !exists(third) {
		t.Fatal("no está el archivo")
	}
	e.sql(t, `DELETE FROM projects WHERE slug = 'jig'`)
	if err := svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if exists(third) {
		t.Error("el archivo sobrevive a su proyecto")
	}
}

// Lo que no cabe se nombra: en el índice del archivo y en la página.
func TestExportarProyectoDiceLoQueRecorta(t *testing.T) {
	e := exportEnv(t)
	e.srv.SetDescargaTopes(10, 2, 3)
	id := e.pedirExportacion(t)
	files := e.bajarExportacion(t, id)
	for name := range files {
		if strings.HasPrefix(name, "codigo/") {
			t.Errorf("el código pasaba el tope y va %s", name)
		}
	}
	if !strings.Contains(files["LEEME.md"], "El código no va") {
		t.Errorf("el índice no dice que falta el código:\n%s", files["LEEME.md"])
	}
	expect(t, e.get(t, expBase), 200, "Recortado en este archivo", "El código no va")
}

func TestExportarProyectoCuentaEnElEspacio(t *testing.T) {
	ctx := context.Background()
	e := exportEnv(t)
	e.srv.Space().Total = 1 << 40 // un tope de la instalación basta para que se cuente
	id := e.pedirExportacion(t)
	held := func() (n int) {
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM storage_holds WHERE import_id = $1 AND bytes > 0`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if held() != 1 {
		t.Fatal("el archivo no cuenta en el espacio")
	}
	e.sql(t, `UPDATE project_exports SET expires_at = now() - interval '1 second' WHERE id = $1`, id)
	if err := e.srv.ProjectExports().Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if held() != 0 {
		t.Error("borrado el archivo, sigue apartado su sitio")
	}
}
