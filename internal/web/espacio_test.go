package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
)

// Ajustes → Espacio enseña lo que ocupa cada proyecto y versión de mayor a menor, y en el tope el adjunto se rechaza con el
// camino para liberar.
func TestAjustesEspacio(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB = 10 })
	e.login(t)
	lastJigd.bytes["jig"] = 6 << 20
	if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "cambio": {"3"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	if w := e.postFiles(t, "/equipo/jig/versiones/v0.1/adjuntos", map[string][]byte{"app.bin": make([]byte, 1<<20)}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir: %d", w.Code)
	}
	b := expect(t, e.get(t, "/ajustes/espacio"), 200, "Espacio de equipo", "7 MB de 10 MB", "equipo/jig v0.1", "Ver versión", "Borrar proyecto", `href="/equipo/jig/ajustes/avanzado#bor-t"`)
	if strings.Index(b, "Código e historial") > strings.Index(b, "de la versión") {
		t.Error("de mayor a menor: el código ocupa más que el adjunto")
	}
	if q := lastJigd.quotas["jig"]; q < 6<<20 || q > 9<<20 {
		t.Errorf("tope puesto en jig: %d", q)
	}

	w := e.postFiles(t, "/equipo/jig/versiones/v0.1/adjuntos", map[string][]byte{"grande.bin": make([]byte, 4<<20)})
	if w.Code != http.StatusSeeOther && w.Code != http.StatusPaymentRequired {
		t.Fatalf("sin sitio: %d", w.Code)
	}
	if w.Code == http.StatusSeeOther {
		w = e.follow(t, w, w.Header().Get("Location"))
	}
	if body := w.Body.String(); !strings.Contains(body, "No queda espacio") || !strings.Contains(body, "Ajustes → Tu trabajo → Espacio") {
		t.Fatalf("el rechazo no dice dónde liberar: %d", w.Code)
	}
}
