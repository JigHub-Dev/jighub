package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// «Actualizar» enseña tres archivos: lo dice, y al enviarlo los demás siguen en la propuesta.
func TestActualizarNoDescartaLosArchivosQueNoMuestra(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	patch := ""
	for _, n := range []string{"uno", "dos", "tres", "cuatro"} {
		patch += "diff --git a/docs/" + n + ".md b/docs/" + n + ".md\nnew file mode 100644\n--- /dev/null\n+++ b/docs/" + n + ".md\n@@ -0,0 +1 @@\n+" + n + "\n"
	}
	if w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Cuatro archivos"}, "modo": {"parche"}, "parche": {patch}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %s", w.Code, w.Body.String())
	}
	b := e.get(t, "/equipo/jig/propuestas/1/actualizar").Body.String()
	if !strings.Contains(b, "(1 sin mostrar)") || strings.Contains(b, "docs/cuatro.md") {
		t.Fatal("el formulario no dice que hay un archivo que no enseña")
	}
	w := e.postForm(t, "/equipo/jig/propuestas/1/actualizar", url.Values{"version": {"1"}, "modo": {"archivo"},
		"ruta": {"docs/uno.md", "docs/dos.md", "docs/tres.md"}, "contenido": {"UNO\n", "dos\n", "tres\n"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("actualizar: %d %s", w.Code, w.Body.String())
	}
	// La pestaña «Archivos» pinta el diff en el navegador: la lista de la versión está en su diff.json.
	expect(t, e.get(t, "/equipo/jig/propuestas/1/diff.json?v=2"), http.StatusOK, "docs/cuatro.md", "+UNO")
}
