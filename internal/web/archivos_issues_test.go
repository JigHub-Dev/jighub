package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// Un adjunto copiado del origen lo ve quien puede leer el texto que lo nombra, y siempre como descarga: aunque sea una
// página o un SVG con código, no se interpreta en este dominio.
func TestIssueArchivoCopiadoSiempreSeDescarga(t *testing.T) {
	w := newWikiEnv(t)
	ctx := context.Background()
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	expect(t, w.cpost(t, issuesDeJig+"/1/comentarios", url.Values{"body": {"adjunto"}}), http.StatusSeeOther)
	cid := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE role = 'comment' AND subject_kind = 'issue'`))
	ana := mustUser(t, w.env, "ana")
	id := uuid.New()
	const html = "<html><script>alert(document.cookie)</script></html>"
	if err := w.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: id, ProjectID: w.project.ID, CommentID: cid, UploaderID: ana.ID,
		Data: []byte(html), FileName: "informe.html"}); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `UPDATE conv_comments SET body = $2 WHERE id = $1`, cid, "[informe.html](-/archivo/"+id.String()+")")
	file := issuesDeJig + "/-/archivo/" + id.String()

	res := w.as(nil).get(t, file)
	if res.Code != http.StatusOK || res.Body.String() != html {
		t.Fatalf("descarga: %d", res.Code)
	}
	for h, want := range map[string]string{"Content-Type": "application/octet-stream", "X-Content-Type-Options": "nosniff",
		"Cache-Control": "private, no-store", "Content-Security-Policy": "default-src 'none'; sandbox"} {
		if got := res.Header().Get(h); got != want {
			t.Errorf("%s: %q", h, got)
		}
	}
	if d := res.Header().Get("Content-Disposition"); !strings.HasPrefix(d, "attachment;") {
		t.Errorf("Content-Disposition: %q", d)
	}
	// Por la ruta de las imágenes no sale: allí se entregaría para verla.
	w.ve(t, issuesDeJig+"/-/imagen/"+id.String(), w.ana, http.StatusNotFound)
	// Y no vale para otro proyecto.
	org := mustOrg(t, w.env)
	if _, err := w.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	w.ve(t, "/equipo/otro/issues/-/archivo/"+id.String(), w.ana, http.StatusNotFound)

	// Oculto el texto, solo quien modera; proyecto privado, solo quien lo lee.
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid.String()+"/ocultar", url.Values{"motivo": {"fuera-de-tema"}}), http.StatusSeeOther)
	w.ve(t, file, nil, http.StatusNotFound)
	w.ve(t, file, w.carla, http.StatusNotFound)
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid.String()+"/mostrar", url.Values{}), http.StatusSeeOther)
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	w.ve(t, file, nil, http.StatusNotFound)
	w.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, w.project.ID)

	// En cuarentena no lo baja nadie.
	w.sql(t, `UPDATE issue_images SET quarantined_at = now() WHERE id = $1`, id)
	w.ve(t, file, w.ana, http.StatusNotFound)
}

// Lo copiado en la conversación de un cambio (un pull request migrado) sigue los permisos del proyecto, y un texto de otra
// clase no sirve archivos aunque los nombre.
func TestIssueArchivoCopiadoEnUnCambio(t *testing.T) {
	w := newWikiEnv(t)
	ana := mustUser(t, w.env, "ana")
	for kind, want := range map[string]int{"land": http.StatusOK, "discussion": http.StatusNotFound} {
		id := uuid.New()
		cid := uuid.MustParse(w.text(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
			VALUES ($1, $2, '1', 'comment', 'system', 'github:octo', $3) RETURNING id::text`, w.project.ID, kind,
			"[a.zip](/equipo/jig/issues/-/archivo/"+id.String()+")"))
		if err := w.q.InsertImportedFile(context.Background(), store.InsertImportedFileParams{ID: id, ProjectID: w.project.ID, CommentID: cid,
			UploaderID: ana.ID, Data: []byte("zip"), FileName: "a.zip"}); err != nil {
			t.Fatal(err)
		}
		file := issuesDeJig + "/-/archivo/" + id.String()
		w.ve(t, file, nil, want)
		w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
		w.ve(t, file, nil, http.StatusNotFound)
		w.ve(t, file, w.leo, http.StatusNotFound)
		w.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, w.project.ID)
	}
}

// Lo copiado en un proyecto privado (imagen, adjunto, imagen de la wiki y adjunto de versión) no lo ve nadie de fuera: ni sin
// cuenta, ni con cuenta sin acceso, ni quien manda en otra organización, tampoco pidiéndolo por la ruta de un proyecto suyo.
func TestCopiadoDeUnProyectoPrivadoSoloQuienLoLee(t *testing.T) {
	w := newWikiEnv(t, conImagenes)
	ctx := rls.Maintenance(context.Background(), "prueba: otra organización")
	w.as(w.ana)
	img, md := w.subida(t)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {md}}), http.StatusSeeOther)
	cid := uuid.MustParse(w.text(t, `SELECT comment_id::text FROM issue_images`))
	file := uuid.New()
	if err := w.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: file, ProjectID: w.project.ID, CommentID: cid,
		UploaderID: mustUser(t, w.env, "ana").ID, Data: []byte("registro privado"), FileName: "registro.log"}); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `UPDATE conv_comments SET body = body || $2 WHERE id = $1`, cid, " [registro.log](-/archivo/"+file.String()+")")
	expect(t, w.upload(t, photo(t)), http.StatusSeeOther)
	wikiImage := w.text(t, `SELECT id::text FROM wiki_images`)
	if res := w.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "cambio": {"1"}, "accion": {"publicar"}}); res.Code != http.StatusSeeOther {
		t.Fatalf("publicar la versión: %d", res.Code)
	}
	if res := w.postFiles(t, "/equipo/jig/versiones/v0.1/adjuntos", map[string][]byte{"nota-plano.zip": []byte("plano privado")}); res.Code != http.StatusSeeOther {
		t.Fatalf("subir el adjunto: %d", res.Code)
	}

	org, err := w.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "ajena", Name: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := w.q.CreateUser(ctx, store.CreateUserParams{Handle: "zoe", DisplayName: "zoe"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: other.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "suyo", Name: "suyo", JigdProject: "zoe-suyo", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	zoe := w.loginAs(t, "zoe")

	paths := func(project string) []string {
		return []string{project + "/issues/-/imagen/" + img, project + "/issues/-/archivo/" + file.String(),
			project + "/wiki/-/imagen/" + wikiImage, project + "/versiones/v0.1/descargar/nota-plano.zip"}
	}
	api := func(project, id, token string) int {
		r := httptest.NewRequest(http.MethodGet, origin+"/api/v1/projects/"+project+"/issue-images/"+id, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		w.h.ServeHTTP(res, r)
		return res.Code
	}
	anaToken := w.as(w.ana).newToken(t, "de-ana", "project.read")
	leoToken := w.as(w.leo).newToken(t, "de-leo", "project.read")
	zoeToken := w.as(zoe).newToken(t, "de-zoe", "project.read")

	// Público, se entrega: así las negativas de abajo no salen de una ruta mal puesta.
	for _, path := range paths("/equipo/jig") {
		w.ve(t, path, nil, http.StatusOK)
	}
	w.ve(t, "/ajena/suyo/issues", zoe, http.StatusOK)

	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	for _, path := range paths("/equipo/jig") {
		for _, who := range []*http.Cookie{nil, w.leo, zoe} {
			w.ve(t, path, who, http.StatusNotFound)
		}
		w.ve(t, path, w.ana, http.StatusOK)
		w.ve(t, path, w.carla, http.StatusOK)
	}
	// El identificador de lo ajeno no vale en un proyecto propio.
	for _, path := range paths("/ajena/suyo") {
		w.ve(t, path, zoe, http.StatusNotFound)
	}
	for _, id := range []string{img, file.String()} {
		for who, token := range map[string]string{"sin token": "", "leo": leoToken, "zoe": zoeToken} {
			if code := api("equipo/jig", id, token); code != http.StatusNotFound {
				t.Errorf("API, %s: %d", who, code)
			}
		}
		if code := api("ajena/suyo", id, zoeToken); code != http.StatusNotFound {
			t.Errorf("API, zoe en su proyecto: %d", code)
		}
	}
	if code := api("equipo/jig", img, anaToken); code != http.StatusOK {
		t.Errorf("API, ana: %d", code)
	}

	// En cuarentena no lo ve nadie, aunque el proyecto sea público.
	w.sql(t, `UPDATE projects SET visibility = 'public', quarantined_at = now() WHERE id = $1`, w.project.ID)
	for _, path := range paths("/equipo/jig") {
		for _, who := range []*http.Cookie{nil, w.leo, zoe, w.ana} {
			w.ve(t, path, who, http.StatusNotFound)
		}
	}
	for _, token := range []string{"", anaToken, zoeToken} {
		if code := api("equipo/jig", img, token); code != http.StatusNotFound {
			t.Errorf("API en cuarentena: %d", code)
		}
	}
}

// Con la sección Issues apagada se sigue bajando lo copiado en la conversación de un cambio, y lo de un issue deja de salir.
// Los permisos del proyecto no cambian.
func TestArchivosConIssuesApagado(t *testing.T) {
	w := newWikiEnv(t)
	ana := mustUser(t, w.env, "ana")
	files := map[string]string{}
	for _, kind := range []string{"land", "issue"} {
		id := uuid.New()
		cid := uuid.MustParse(w.text(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
			VALUES ($1, $2, '1', 'comment', 'system', 'github:octo', $3) RETURNING id::text`, w.project.ID, kind,
			"[a.zip](/equipo/jig/issues/-/archivo/"+id.String()+")"))
		if err := w.q.InsertImportedFile(context.Background(), store.InsertImportedFileParams{ID: id, ProjectID: w.project.ID, CommentID: cid,
			UploaderID: ana.ID, Data: []byte("zip"), FileName: "a.zip"}); err != nil {
			t.Fatal(err)
		}
		files[kind] = issuesDeJig + "/-/archivo/" + id.String()
	}
	w.sql(t, `UPDATE projects SET issues_off = true WHERE id = $1`, w.project.ID)
	w.ve(t, files["land"], nil, http.StatusOK)
	w.ve(t, files["issue"], nil, http.StatusNotFound)
	w.ve(t, files["issue"], w.ana, http.StatusNotFound)
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	w.ve(t, files["land"], nil, http.StatusNotFound)
	w.ve(t, files["land"], w.leo, http.StatusNotFound)
	w.ve(t, files["land"], w.ana, http.StatusOK)
	// Encendida otra vez, lo del issue vuelve.
	w.sql(t, `UPDATE projects SET issues_off = false WHERE id = $1`, w.project.ID)
	w.ve(t, files["issue"], w.ana, http.StatusOK)
}

// Lo copiado en una discusión se baja desde su página con la ruta relativa `-/…`: con las discusiones encendidas, aunque las
// de Issues no lo estén, y sigue bajándose en el proyecto al que se traslade.
func TestArchivosEnDiscusiones(t *testing.T) {
	w := newWikiEnv(t)
	ctx := context.Background()
	ana := mustUser(t, w.env, "ana")
	org := mustOrg(t, w.env)
	if _, err := w.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `UPDATE projects SET discussions_on = true`)
	w.sql(t, `INSERT INTO discussion_categories (project_id, slug, name, kind) VALUES ($1, 'ideas', 'Ideas', 'general') ON CONFLICT DO NOTHING`, w.project.ID)
	w.sql(t, `INSERT INTO discussions (project_id, number, category_id, title, author_name)
		SELECT project_id, 1, id, 'hilo', 'github:octo' FROM discussion_categories WHERE project_id = $1 AND slug = 'ideas'`, w.project.ID)
	id := uuid.New()
	cid := uuid.MustParse(w.text(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
		VALUES ($1, 'discussion', '1', 'description', 'system', 'github:octo', $2) RETURNING id::text`, w.project.ID, "[a.zip](-/archivo/"+id.String()+")"))
	if err := w.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: id, ProjectID: w.project.ID, CommentID: cid,
		UploaderID: ana.ID, Data: []byte("zip"), FileName: "a.zip"}); err != nil {
		t.Fatal(err)
	}
	file := "/equipo/jig/discusiones/-/archivo/" + id.String()
	w.ve(t, file, nil, http.StatusOK)
	w.sql(t, `UPDATE projects SET issues_off = true WHERE id = $1`, w.project.ID)
	w.ve(t, file, nil, http.StatusOK)

	w.sql(t, `UPDATE discussions SET hidden = true WHERE project_id = $1`, w.project.ID)
	w.ve(t, file, nil, http.StatusNotFound)
	w.ve(t, file, w.leo, http.StatusNotFound)
	w.sql(t, `UPDATE discussions SET hidden = false WHERE project_id = $1`, w.project.ID)

	w.sql(t, `UPDATE projects SET discussions_on = false WHERE id = $1`, w.project.ID)
	w.ve(t, file, w.ana, http.StatusNotFound)
	w.ve(t, issuesDeJig+"/-/archivo/"+id.String(), w.ana, http.StatusNotFound)
	w.sql(t, `UPDATE projects SET discussions_on = true WHERE id = $1`, w.project.ID)

	w.as(w.ana)
	expect(t, w.cpost(t, "/equipo/jig/discusiones/1/trasladar", url.Values{"proyecto": {"otro"}}), http.StatusSeeOther)
	w.ve(t, "/equipo/otro/discusiones/-/archivo/"+id.String(), w.ana, http.StatusOK)
	w.ve(t, file, w.ana, http.StatusNotFound)
}
