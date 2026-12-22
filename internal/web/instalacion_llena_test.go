package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/config"
)

// Con la instalación en su tope se sigue entrando, leyendo, borrando y descargando los datos; solo se rechaza lo que añade
// contenido, con un mensaje que no culpa a la persona.
func TestConLaInstalacionLlenaSoloSeRechazaLoQueAnade(t *testing.T) {
	e := newSubEnv(t, func(c *config.Config) { c.StorageTotalMB = 1 }) // entra con su sesión
	e.toy.mu.Lock()
	e.toy.used = 4 << 20
	e.toy.mu.Unlock()

	expect(t, e.get(t, "/equipo/jig/"), 200)
	expect(t, e.get(t, "/equipo/jig/archivo/a.go"), 200)

	w := e.upload(t, subForm("x"), subJSON, subFile{"n.txt", "1\n"})
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "no queda sitio en el servidor") {
		t.Fatalf("subir con la instalación llena: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "tu cuenta") || e.toy.lands() != 0 {
		t.Fatalf("ni culpa a la persona ni llega a jig: %d %s", e.toy.lands(), w.Body.String())
	}
	e.noLeftovers(t)

	h := gesAbrir(t, e.env, "/equipo/jig/eliminar/logo.png")
	edRedirect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(2, h, "logo.png", "ya no se usa")), "/equipo/jig/cambio/3")

	expect(t, e.get(t, "/ajustes/datos"), 200, "/ajustes/datos/descargar")
	expect(t, e.get(t, "/ajustes/datos/descargar"), 200)
}
