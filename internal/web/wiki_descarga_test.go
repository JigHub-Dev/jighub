package web_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Quien lee la wiki se la lleva entera; lo que no puede leer el proyecto, no.
func TestWikiEnZip(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Uno", "contenido de la primera", "")
	res := w.as(w.leo).get(t, wikiBase+"/-/descargar")
	if res.Code != http.StatusOK {
		t.Fatalf("%d %s", res.Code, res.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(res.Body.Bytes()), int64(res.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "uno.md" || zr.File[0].Comment != "Uno" || zr.Comment != "jighub-wiki" {
		t.Errorf("archivos: %v", zr.File)
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	if res := w.as(w.leo).get(t, wikiBase+"/-/descargar"); res.Code != http.StatusNotFound {
		t.Errorf("sin acceso: %d", res.Code)
	}
}

// Los archivos de la wiki van en el zip y vuelven a entrar al traerlo, como descarga y con sus enlaces puestos. Uno de otro
// proyecto no sale en el zip ni entra porque una página lo nombre, y el nombre que trae el zip no lleva rutas.
func TestWikiZipConArchivos(t *testing.T) {
	w := newWikiEnv(t)
	ctx := context.Background()
	insert := func(project uuid.UUID, name, data string) string {
		return w.text(t, `INSERT INTO wiki_images (project_id, name, mime, data, uploaded_by_name, file_name)
			VALUES ($1, $2, 'application/octet-stream', convert_to($3, 'UTF8'), 'ana', $2) RETURNING id::text`, project, name, data)
	}
	other, err := w.q.CreateProject(ctx, store.CreateProjectParams{OrgID: w.project.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	mine := insert(w.project.ID, "guia.pdf", "la guía")
	theirs := insert(other.ID, "secreto.txt", "de otro proyecto")
	w.create(t, "Uno", "[guía](-/imagen/"+mine+") y [ajeno](-/imagen/"+theirs+")", "")

	res := w.as(w.carla).get(t, wikiBase+"/-/descargar")
	zr, err := zip.NewReader(bytes.NewReader(res.Body.Bytes()), int64(res.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range zr.File {
		names[f.Name] = f.Comment
	}
	if len(names) != 2 || names["-/imagen/"+mine] != "guia.pdf" {
		t.Fatalf("archivos: %v", names)
	}

	// Traído de nuevo, sin la página ni el archivo de antes; el segundo archivo llega con un nombre que se quiere salir.
	expect(t, w.cpost(t, wikiBase+"/uno/borrar", w.seen(t, "uno", url.Values{"confirmo": {"si"}})), http.StatusSeeOther)
	w.sql(t, `DELETE FROM wiki_images WHERE id = $1`, mine)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	_ = zw.SetComment(zr.Comment)
	for _, f := range zr.File {
		body := f.Name
		if rc, err := f.Open(); err == nil {
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			body = string(b)
		}
		if strings.HasSuffix(f.Name, ".md") {
			body += " [malo](-/imagen/malo)"
		}
		out, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Comment: f.Comment})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = out.Write([]byte(body))
	}
	bad, err := zw.CreateHeader(&zip.FileHeader{Name: "-/imagen/malo", Comment: `..\..\etc/../passwd`})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = bad.Write([]byte("<script>alert(1)</script>"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	token := w.as(w.ana).newToken(t, "traer", "project.land", "project.read")
	req := httptest.NewRequest(http.MethodPost, origin+"/api/v1/projects/equipo/jig/wiki/import", bytes.NewReader(buf.Bytes()))
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("Authorization", "Bearer "+token)
	in := httptest.NewRecorder()
	w.h.ServeHTTP(in, req)
	var out struct {
		Created int `json:"created"`
		Images  int `json:"images"`
	}
	if err := json.Unmarshal(in.Body.Bytes(), &out); err != nil || in.Code != http.StatusOK || out.Created != 1 || out.Images != 2 {
		t.Fatalf("traer: %d %s", in.Code, in.Body.String())
	}
	w.as(w.carla)
	got := w.text(t, `SELECT id::text FROM wiki_images WHERE project_id = $1 AND file_name = 'guia.pdf'`, w.project.ID)
	body := w.body(t, "uno")
	if !strings.Contains(body, "[guía](-/imagen/"+got+")") || !strings.Contains(body, "-/imagen/"+theirs) {
		t.Errorf("enlaces: %s", body)
	}
	if w.count(t, `SELECT count(*) FROM wiki_images WHERE project_id = $1 AND file_name = 'passwd' AND mime = 'application/octet-stream'`, w.project.ID) != 1 {
		t.Error("el nombre guardado lleva rutas o no quedó como archivo")
	}
	dl := w.get(t, wikiBase+"/-/imagen/"+got)
	if dl.Code != http.StatusOK || dl.Body.String() != "la guía" || !strings.HasPrefix(dl.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("descarga: %d %v", dl.Code, dl.Header())
	}
	expect(t, w.get(t, wikiBase+"/-/imagen/"+theirs), http.StatusNotFound)
}
