package web_test

import (
	"archive/zip"
	"bytes"
	"net/http"
	"testing"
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
