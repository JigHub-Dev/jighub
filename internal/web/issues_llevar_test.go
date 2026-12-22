package web_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jobs"
	"jighub/internal/store"
)

// llevarEnv es una instalación con la cola de exportar e importar puesta (sin arrancar: la prueba corre los trabajos a mano) y
// su dueña con la identidad recién confirmada.
func llevarEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.login(t)
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithIssueExports(e.srv.IssueExports()), jobs.WithIssueLoads(e.srv.IssueLoads()))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	ana, err := e.q.GetUserByHandle(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, ana.ID)
	return e
}

// lastID es la última fila de la tabla, o nada.
func (e *env) lastID(t *testing.T, table string) string {
	t.Helper()
	var id string
	err := e.pl.QueryRow(context.Background(), "SELECT id::text FROM "+table+" ORDER BY created_at DESC LIMIT 1").Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	return id
}

// upload manda data como el formulario de subida.
func (e *env) upload(t *testing.T, path string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("archivo", "issues.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// De una instalación a otra por las pantallas: exportar, descargar, subir, confirmar y leer lo que llegó.
func TestLlevarIssuesPorLaWeb(t *testing.T) {
	ctx := context.Background()
	from := llevarEnv(t)
	base := "/equipo/jig/issues"
	if w := from.post(t, base, url.Values{"titulo": {"Falla al entrar"}, "body": {"Pasa con @ana"}, "plantilla": {"-"}, "tipo": {"issue"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir el issue: %d %s", w.Code, body(w))
	}
	expect(t, from.get(t, base+"/exportar"), 200, "Preparar el archivo")
	if w := from.post(t, base+"/exportar", url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", w.Code)
	}
	export := from.lastID(t, "issue_exports")
	if export == "" {
		t.Fatal("no se anotó la exportación")
	}
	if err := from.srv.IssueExports().Run(ctx, uuid.MustParse(export)); err != nil {
		t.Fatal(err)
	}
	expect(t, from.get(t, base+"/exportar"), 200, "Descargar")
	w := from.get(t, base+"/exportar/run/"+export)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("descargar: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	zip, err := io.ReadAll(w.Result().Body)
	if err != nil {
		t.Fatal(err)
	}

	to := llevarEnv(t)
	at := base + "/importar-jighub"
	expect(t, to.get(t, at), 200, "Subir y comprobar")
	// El tope del cuerpo de esta ruta es el del archivo, no el de un formulario: algo grande que no es un zip llega y se explica.
	if w := to.upload(t, at, bytes.Repeat([]byte("a"), 3<<20)); w.Code != http.StatusSeeOther {
		t.Fatalf("basura de 3 MiB: %d", w.Code)
	}
	if to.lastID(t, "issue_file_imports") != "" {
		t.Fatal("un archivo que no es un zip no se anota")
	}
	if w := to.upload(t, at, zip); w.Code != http.StatusSeeOther || w.Header().Get("Location") != at {
		t.Fatalf("subir: %d %s", w.Code, body(w))
	}
	load := to.lastID(t, "issue_file_imports")
	if load == "" {
		t.Fatal("no se anotó el archivo")
	}
	if err := to.srv.IssueLoads().Run(ctx, uuid.MustParse(load)); err != nil {
		t.Fatal(err)
	}
	expect(t, to.get(t, at), 200, "Falta confirmar")
	if w := (&env{h: to.h, q: to.q}).get(t, at); w.Code == http.StatusOK {
		t.Errorf("sin sesión se ve la importación: %d", w.Code)
	}
	if w := to.post(t, at+"/run/"+load+"/confirmar", url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmar: %d %s", w.Code, body(w))
	}
	// Mientras el archivo está por entrar no se reparten números: se dice en vez de esperar al cierre de quien lo mete.
	if w := to.post(t, base, url.Values{"titulo": {"A la vez"}, "plantilla": {"-"}, "tipo": {"issue"}}, nil); !strings.Contains(body(w), "Se están trayendo los issues") {
		t.Errorf("abrir un issue mientras entra el archivo: %d", w.Code)
	}
	if err := to.srv.IssueLoads().Run(ctx, uuid.MustParse(load)); err != nil {
		t.Fatal(err)
	}
	expect(t, to.get(t, at), 200, "Importado", "Quién es quién")
	expect(t, to.get(t, base), 200, "Falla al entrar")
	page := to.get(t, base+"/1")
	html := body(page)
	if page.Code != 200 || !strings.Contains(html, "importado:ana") || strings.Contains(html, "confirmó que aquí es") {
		t.Fatalf("la ficha: %d", page.Code)
	}
	if w := to.post(t, at+"/nombres", url.Values{"name": {"importado:ana"}, "handle": {"ana"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("proponer: %d", w.Code)
	}
	expect(t, to.get(t, at), 200, "Sí, soy yo")
	if w := to.post(t, at+"/nombres/confirmar", url.Values{"name": {"importado:ana"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmar el nombre: %d", w.Code)
	}
	expect(t, to.get(t, base+"/1"), 200, "confirmó que aquí es @ana")

	// En un issue que llegó transferido, los nombres importados son los de otro proyecto: no se les pone el vínculo de este.
	org, err := to.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	other, err := to.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	to.sql(t, `INSERT INTO issue_transfers (from_project_id, from_number, to_project_id, to_number, transferred_by)
		SELECT $1, 9, id, 1, 'ana' FROM projects WHERE slug = 'jig'`, other.ID)
	if html := body(to.get(t, base+"/1")); strings.Contains(html, "confirmó que aquí es") {
		t.Error("un issue transferido enseña el vínculo")
	}
}
