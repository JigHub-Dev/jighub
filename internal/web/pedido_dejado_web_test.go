package web_test

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// Lo dejado en un pedido es contenido ajeno: en un proyecto privado no lo baja un extraño, y en línea solo sale lo que por su
// contenido es una imagen. Lo demás, se llame como se llame, baja como archivo.
func TestLoDejadoSeDescargaSinEjecutarse(t *testing.T) {
	w := newWikiEnv(t)
	ctx := rls.Maintenance(context.Background(), "prueba: lo dejado en un pedido")
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	ana := mustUser(t, w.env, "ana")
	linked := func() bool {
		t.Helper()
		res := w.get(t, issuesDeJig+"/1")
		expect(t, res, http.StatusOK)
		return strings.Contains(res.Body.String(), `href="/equipo/jig/pedido/1"`)
	}
	if linked() {
		t.Error("sin nada dejado, la ficha ya enlaza el pedido")
	}
	leave := func(name string, data []byte) string {
		t.Helper()
		n := int32(1)
		f, err := w.q.InsertRequestFile(ctx, store.InsertRequestFileParams{ProjectID: w.project.ID, IssueNumber: &n, Name: name,
			Bytes: int64(len(data)), CreatedBy: &ana.ID, OwnerID: &ana.ID, CreatedByName: ana.Handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.q.InsertRequestFileVersion(ctx, store.InsertRequestFileVersionParams{FileID: f.ID, ProjectID: w.project.ID,
			Rev: f.Rev, Data: data, ByID: &ana.ID, ByName: ana.Handle}); err != nil {
			t.Fatal(err)
		}
		return "/equipo/jig/pedido-archivo/" + f.ID.String()
	}
	picture := photo(t)
	image := leave("captura.jpg", picture)
	if !linked() {
		t.Error("con un archivo dejado, la ficha no enlaza el pedido")
	}
	hostile := []byte(`<html><script>alert(1)</script></html>`)
	downloads := map[string][]byte{
		leave("pagina.html", hostile): hostile,
		leave("falsa.png", hostile):   hostile,
		leave("dibujo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)): []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`),
		leave("notas.md", []byte("# hola\n<script>alert(1)</script>\n")):                           []byte("# hola\n<script>alert(1)</script>\n"),
	}
	safe := func(path string, h http.Header) {
		t.Helper()
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "sandbox; default-src 'none'" ||
			!strings.HasPrefix(h.Get("Cache-Control"), "private") {
			t.Errorf("%s: cabeceras %v", path, h)
		}
	}

	res := w.get(t, image)
	if res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), picture) || res.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.HasPrefix(res.Header().Get("Content-Disposition"), "inline; filename=") {
		t.Errorf("imagen: %d %v", res.Code, res.Header())
	}
	safe(image, res.Header())
	for path, data := range downloads {
		res := w.get(t, path)
		h := res.Header()
		if res.Code != http.StatusOK || !bytes.Equal(res.Body.Bytes(), data) || h.Get("Content-Type") != "application/octet-stream" ||
			!strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
			t.Errorf("%s: %d %v", path, res.Code, h)
		}
		safe(path, h)
	}

	// Con ?rev=N sale esa versión; sin él, la de ahora. Lo que no es un número de versión guardada no existe.
	note := leave("informe.txt", []byte("primera"))
	fileID := uuid.MustParse(note[strings.LastIndex(note, "/")+1:])
	second, err := w.q.ReviseRequestFile(ctx, store.ReviseRequestFileParams{ProjectID: w.project.ID, ID: fileID, Bytes: 7})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.q.InsertRequestFileVersion(ctx, store.InsertRequestFileVersionParams{FileID: fileID, ProjectID: w.project.ID,
		Rev: second.Rev, Data: []byte("segunda"), ByID: &ana.ID, ByName: ana.Handle}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{note: "segunda", note + "?rev=1": "primera", note + "?rev=2": "segunda"} {
		res := w.get(t, path)
		if res.Code != http.StatusOK || res.Body.String() != want {
			t.Errorf("%s: %d %q, se esperaba %q", path, res.Code, res.Body.String(), want)
		}
		safe(path, res.Header())
	}
	for _, rev := range []string{"", "0", "-1", "x", "3", "4294967297"} {
		if res := w.get(t, note+"?rev="+rev); res.Code != http.StatusNotFound {
			t.Errorf("rev=%q: %d", rev, res.Code)
		}
	}

	// Público lo baja cualquiera; privado, ni una cuenta sin rol ni quien no ha entrado.
	if res := w.as(w.leo).get(t, image); res.Code != http.StatusOK {
		t.Errorf("público, leo: %d", res.Code)
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	if res := w.as(w.ana).get(t, image); res.Code != http.StatusOK {
		t.Errorf("privado, ana: %d", res.Code)
	}
	for who, cookie := range map[string]*http.Cookie{"leo": w.leo, "sin cuenta": nil} {
		res := w.as(cookie).get(t, image)
		if res.Code != http.StatusNotFound || bytes.Contains(res.Body.Bytes(), picture) {
			t.Errorf("privado, %s: %d", who, res.Code)
		}
	}
}
