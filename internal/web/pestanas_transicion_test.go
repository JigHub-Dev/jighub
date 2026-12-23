package web_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Dos filas de pestañas con el mismo view-transition-name cancelan la transición de la página. La principal es la de
// `ui.Tabs`; cualquier otra escrita a mano es secundaria (`tabs-sub`), con su propio nombre.
func TestLasFilasSecundariasDePestanasTienenNombrePropio(t *testing.T) {
	files, err := filepath.Glob("vistas/*/*.templ")
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `class="tabs"`) {
			t.Errorf("%s: una fila escrita a mano lleva class=\"tabs tabs-sub\"", f)
		}
	}
}
