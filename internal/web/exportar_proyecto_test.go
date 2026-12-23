package web_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"lukechampine.com/blake3"

	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/projectexport"
)

const expBase = "/equipo/jig/ajustes/exportar"

// exportEnv es el proyecto con el jig falso de las descargas, la cola puesta (sin arrancar: la prueba corre el trabajo a mano)
// y su dueña con la identidad recién confirmada.
func exportEnv(t *testing.T) *env {
	t.Helper()
	e, _ := exportEnvJig(t)
	return e
}

func exportEnvJig(t *testing.T) (*env, *dlJigd) {
	t.Helper()
	e, d := newDlEnv(t)
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithProjectExports(e.srv.ProjectExports()))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	e.sessionFor(t, mustUser(t, e, "ana").ID)
	return e, d
}

// conHistoria marca la casilla de la historia.
var conHistoria = url.Values{"historia": {"1"}}

func (e *env) pedirExportacion(t *testing.T) string {
	t.Helper()
	return e.pedirExportacionCon(t, url.Values{})
}

func (e *env) pedirExportacionCon(t *testing.T, form url.Values) string {
	t.Helper()
	if w := e.post(t, expBase, form, nil); w.Code != http.StatusSeeOther {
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
	e.sql(t, `UPDATE releases SET withdrawn_at = now(), withdrawn_reason = 'motivo-de-retirada' WHERE tag = 'v1'`)
	e.sql(t, `INSERT INTO webhooks (org_id, name, url, secret_sealed, created_by)
		SELECT id, 'aviso', 'https://webhook-privado.test/h', '\x01', $1 FROM organizations WHERE slug = 'equipo'`, ana.ID)
	e.sql(t, `INSERT INTO security_reports (project_id, reporter_name, title, body)
		SELECT id, 'eva', 'fallo-sin-publicar', 'detalle-del-fallo' FROM projects WHERE slug = 'jig'`)

	// Este jigd no sabe entregar la historia: se dice, con su orden, antes de pedir el archivo.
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
		"ajustes.json", "issues/manifest.json", "issues/comentarios.jsonl", "propuestas/1/propuesta.json", "propuestas/1/comentarios.jsonl", "versiones/v1.json", "versiones/v1.md"} {
		if _, ok := files[name]; !ok {
			t.Errorf("falta %s", name)
		}
	}
	if !strings.Contains(files["ajustes.json"], `"direccion": "jig"`) {
		t.Errorf("ajustes.json: %s", files["ajustes.json"])
	}
	if files["codigo/enlace"] != "README.md" {
		t.Errorf("el enlace va como texto con su destino: %q", files["codigo/enlace"])
	}
	all := strings.Builder{}
	for name, content := range files {
		all.WriteString(name + "\n" + content + "\n")
	}
	for _, want := range []string{"texto-del-issue", "comentario-visible", "notas-publicadas", "motivo-de-retirada"} {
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
	if index.History.Included || index.History.Command != command || !strings.Contains(files["LEEME.md"], "No se pidió") {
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
		if w := e.post(t, expBase, conHistoria, nil); w.Code == http.StatusSeeOther && w.Header().Get("Location") == expBase {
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

// bundleDeJuguete contesta `git_bundle` de una vez, como jig cuando todo cabe en un trozo.
func bundleDeJuguete(data []byte) func(map[string]any) (any, *jigd.Error) {
	sum := blake3.Sum256(data)
	return func(args map[string]any) (any, *jigd.Error) {
		if args["project"] == nil {
			return nil, &jigd.Error{Code: "InvalidArgument", Message: "falta el argumento 'project'"}
		}
		return map[string]any{"project": "jig", "tip": 2, "base": 0, "ref": "refs/heads/main", "head_commit": strings.Repeat("a", 40),
			"base_commit": nil, "size": len(data), "hash": hex.EncodeToString(sum[:]), "offset": 0, "length": len(data), "eof": true,
			"content_base64": base64.StdEncoding.EncodeToString(data)}, nil
	}
}

func TestExportarProyectoConLaHistoria(t *testing.T) {
	e, d := exportEnvJig(t)
	d.bundle = bundleDeJuguete([]byte("# v2 git bundle de prueba"))
	page := expect(t, e.get(t, expBase), 200, "Incluir la historia del código", "Lleva los correos de las firmas", `name="historia" value="1"`)
	if strings.Contains(page, "La historia del código no va") {
		t.Error("la página avisa de que la historia no va")
	}
	if strings.Contains(page, `name="historia" value="1" checked`) {
		t.Error("la casilla de la historia viene marcada")
	}
	files := e.bajarExportacion(t, e.pedirExportacionCon(t, conHistoria))
	if files["historia.bundle"] != "# v2 git bundle de prueba" {
		t.Errorf("historia.bundle: %q", files["historia.bundle"])
	}
	for _, said := range []string{"git clone -b main historia.bundle jig-git", "hasta @2", "Lleva los correos de las firmas"} {
		if !strings.Contains(files["LEEME.md"], said) {
			t.Errorf("el índice no dice %q:\n%s", said, files["LEEME.md"])
		}
	}
	if strings.Contains(files["LEEME.md"], "no va:") || strings.Contains(files["LEEME.md"], "jig git export") {
		t.Errorf("con historia sobra el aviso:\n%s", files["LEEME.md"])
	}
}

// Si jig se niega o la historia no cabe, el resto del zip sale igual y se dice por qué.
func TestExportarProyectoSinLaHistoria(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, reason, said string
		max                int64
	}{
		{"rutas privadas", "private_paths", "[export] private, y jig no deja salir", 0},
		{"contenido privado", "private_content", "reglas de exportación del servidor", 0},
		{"no cabe", "", "lo más que cabe", 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, d := exportEnvJig(t)
			ok := bundleDeJuguete([]byte("# v2 git bundle de prueba"))
			d.bundle = func(args map[string]any) (any, *jigd.Error) {
				if args["project"] != nil && c.reason != "" {
					return nil, &jigd.Error{Code: "Forbidden", Message: "no sale", Details: json.RawMessage(`{"reason":"` + c.reason + `"}`)}
				}
				return ok(args)
			}
			svc := e.srv.ProjectExports()
			if c.max > 0 {
				svc.Max = projectexport.DefaultLimits
				svc.Max.HistoryBytes = c.max
			}
			if w := e.post(t, expBase, conHistoria, nil); w.Code != http.StatusSeeOther {
				t.Fatalf("pedir: %d %s", w.Code, body(w))
			}
			id := e.lastID(t, "project_exports")
			if err := svc.Run(ctx, uuid.MustParse(id)); err != nil {
				t.Fatal(err)
			}
			files := e.bajarExportacion(t, id)
			if _, ok := files["historia.bundle"]; ok {
				t.Error("va historia.bundle")
			}
			if _, ok := files["codigo/README.md"]; !ok {
				t.Error("falta el resto del zip")
			}
			for _, said := range []string{"La historia del código no va", c.said, "jig git export --project "} {
				if !strings.Contains(files["LEEME.md"], said) {
					t.Errorf("el índice no dice %q:\n%s", said, files["LEEME.md"])
				}
			}
			expect(t, e.get(t, expBase), 200, "La historia del código no va: ")
		})
	}
}

// Las discusiones y las tarjetas de tablero van; lo oculto y lo de otros proyectos, no.
func TestExportarProyectoDiscusionesYTableros(t *testing.T) {
	e := exportEnv(t)
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"issue-en-tablero"}, "body": {"cuerpo"}, "plantilla": {"-"}, "tipo": {"issue"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir el issue: %d %s", w.Code, body(w))
	}
	e.sql(t, `INSERT INTO discussion_categories (project_id, slug, name, kind) SELECT id, 'ideas', 'Ideas', 'general' FROM projects WHERE slug = 'jig'
		ON CONFLICT DO NOTHING`)
	for _, d := range []struct {
		n      int
		title  string
		hidden bool
	}{{1, "discusion-visible", false}, {2, "discusion-oculta", true}} {
		e.sql(t, `INSERT INTO discussions (project_id, number, category_id, title, author_name, hidden)
			SELECT c.project_id, $1, c.id, $2, 'ana', $3 FROM discussion_categories c JOIN projects p ON p.id = c.project_id
			WHERE p.slug = 'jig' AND c.slug = 'ideas'`, d.n, d.title, d.hidden)
	}
	for _, c := range []struct{ key, role, text string }{
		{"1", "description", "texto-de-la-discusion"}, {"1", "comment", "respuesta-visible"},
		{"1", "comment", "respuesta-moderada"}, {"2", "description", "texto-de-la-oculta"},
	} {
		e.sql(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
			SELECT id, 'discussion', $1, $2, 'user', 'ana', $3 FROM projects WHERE slug = 'jig'`, c.key, c.role, c.text)
	}
	e.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'spam', 'ana' FROM conv_comments WHERE body = 'respuesta-moderada'`)

	// La imagen que publicó un texto visible va; la de un texto oculto, no, aunque otro la nombre.
	const seen, unseen = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	for id, text := range map[string]string{seen: "texto-de-la-discusion", unseen: "respuesta-moderada"} {
		e.sql(t, `INSERT INTO issue_images (id, project_id, comment_id, uploader_id, mime, data)
			SELECT $1::uuid, c.project_id, c.id, (SELECT id FROM users ORDER BY handle LIMIT 1), 'image/png', 'bytes'::bytea
			FROM conv_comments c WHERE c.body = $2`, id, text)
	}
	e.sql(t, `UPDATE conv_comments SET body = body || ' ![a](-/imagen/' || $1 || ') ![b](-/imagen/' || $2 || ')' WHERE body = 'texto-de-la-discusion'`, seen, unseen)

	// Un tablero con la tarjeta de este proyecto, la de otro y un borrador.
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility)
		SELECT id, 'otro', 'otro', 'otro', 'private' FROM organizations WHERE slug = 'equipo'`)
	e.sql(t, `INSERT INTO issues (project_id, number, title, author_kind, author_name)
		SELECT id, 1, 'tarjeta-de-otro-proyecto', 'user', 'ana' FROM projects WHERE slug = 'otro'`)
	e.sql(t, `INSERT INTO boards (org_id, number, title, description, created_by_name)
		SELECT id, 7, 'Plan', 'descripcion-del-tablero', 'ana' FROM organizations WHERE slug = 'equipo'`)
	e.sql(t, `INSERT INTO board_items (board_id, project_id, issue_number, position, added_by)
		SELECT b.id, p.id, 1, 1024, 'ana' FROM boards b, projects p WHERE b.number = 7 AND p.slug IN ('jig', 'otro')`)
	e.sql(t, `INSERT INTO board_items (board_id, title, position, added_by) SELECT id, 'borrador-de-tarjeta', 2048, 'ana' FROM boards WHERE number = 7`)

	id := e.pedirExportacion(t)
	files := e.bajarExportacion(t, id)
	for _, name := range []string{"discusiones/categorias.json", "discusiones/1/discusion.json", "discusiones/1/comentarios.jsonl", "tableros/7.json"} {
		if _, ok := files[name]; !ok {
			t.Errorf("falta %s", name)
		}
	}
	all := strings.Builder{}
	for name, content := range files {
		all.WriteString(name + "\n" + content + "\n")
	}
	for _, want := range []string{"discusion-visible", "texto-de-la-discusion", "respuesta-visible"} {
		if !strings.Contains(all.String(), want) {
			t.Errorf("debería ir %q", want)
		}
	}
	for _, no := range []string{"discusion-oculta", "texto-de-la-oculta", "respuesta-moderada", "tarjeta-de-otro-proyecto", "borrador-de-tarjeta", "descripcion-del-tablero"} {
		if strings.Contains(all.String(), no) {
			t.Errorf("no puede ir %q", no)
		}
	}
	if _, ok := files["discusiones/-/imagen/"+seen]; !ok {
		t.Error("falta la imagen de la discusión")
	}
	if _, ok := files["discusiones/-/imagen/"+unseen]; ok {
		t.Error("salió la imagen de un texto oculto")
	}
	if !strings.Contains(files["tableros/7.json"], "issue-en-tablero") {
		t.Errorf("falta la tarjeta: %s", files["tableros/7.json"])
	}
	for _, said := range []string{"Discusiones ocultas, que no van: 1.", "Comentarios de discusiones ocultos por moderación, que van sin texto: 1.", "las tarjetas de otros proyectos"} {
		if !strings.Contains(files["LEEME.md"], said) {
			t.Errorf("el índice no dice %q:\n%s", said, files["LEEME.md"])
		}
	}
	// Ocultar una discusión después caduca el archivo ya preparado.
	e.sql(t, `UPDATE discussions SET hidden = true WHERE title = 'discusion-visible'`)
	if got := e.estadoDeExportacion(t, id); got != "expired" {
		t.Errorf("tras ocultar la discusión: %s", got)
	}
}

// Sin marcar la casilla no se pide la historia a jig ni va en el zip.
func TestExportarProyectoLaHistoriaSePideAparte(t *testing.T) {
	e, d := exportEnvJig(t)
	ok := bundleDeJuguete([]byte("# v2 git bundle de prueba"))
	asked := 0
	d.bundle = func(args map[string]any) (any, *jigd.Error) {
		if args["project"] != nil {
			asked++
		}
		return ok(args)
	}
	files := e.bajarExportacion(t, e.pedirExportacion(t))
	if _, ok := files["historia.bundle"]; ok || asked != 0 {
		t.Errorf("sin pedirla va la historia (%d peticiones a jig)", asked)
	}
	if !strings.Contains(files["LEEME.md"], "No se pidió") {
		t.Errorf("el índice no dice que no se pidió:\n%s", files["LEEME.md"])
	}
}
