package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestProposalPatchDownload(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %s", w.Code, w.Body.String())
	}
	w = e.get(t, "/equipo/jig/propuestas/1.diff")
	if b := w.Body.String(); w.Code != 200 || !strings.HasPrefix(b, "diff --git a/docs/guia.md b/docs/guia.md\n") || !strings.Contains(b, "+# Guía\n") {
		t.Fatalf("diff: %d %s", w.Code, b)
	}
	if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="jig-1.diff"` {
		t.Fatalf("nombre: %q", got)
	}
	w = e.get(t, "/equipo/jig/propuestas/1.patch")
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, "Subject: [PATCH] Una guía\n") || !strings.Contains(b, "diff --git ") {
		t.Fatalf("patch: %d %s", w.Code, b)
	}
	for _, path := range []string{"/equipo/jig/propuestas/2.patch", "/equipo/jig/propuestas/1.zip", "/equipo/jig/propuestas/x.diff"} {
		if w = e.get(t, path); w.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	// Lo que no se ve tampoco se descarga.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	e.cookie = nil
	if w = e.get(t, "/equipo/jig/propuestas/1.patch"); w.Code != http.StatusNotFound {
		t.Fatalf("sin sesión en un proyecto privado: %d %s", w.Code, w.Body.String())
	}
}
