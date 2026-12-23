package web_test

import (
	"net/http"
	"strings"
	"testing"
)

// Una imagen al comparar dos puntos de un proyecto (o dos proyectos) se ve antes y después, y pide sesión como la lista.
func TestCompararProyectosImagenes(t *testing.T) {
	pngB, _, _ := rasters(t)
	e := newVisoresEnv(t, map[string][]byte{"img/a.png": pngB, "notas.txt": []byte("hola\n")})
	const url = "/equipo/jig/comparar-con/diff.json?con=equipo/jig&con_en=1&en=1&imagen=1&archivo="
	anon := &env{h: e.h, q: e.q}
	if w := anon.get(t, url+"img/a.png"); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión, proyecto privado: %d", w.Code)
	}
	e.visibilidadDeJig(t, "public")
	if w := anon.get(t, url+"img/a.png"); w.Code != http.StatusUnauthorized {
		t.Errorf("sin sesión, proyecto público: %d", w.Code)
	}
	expect(t, e.get(t, url+"img/a.png"), 200, `"before":{`, `"after":{`, `"same":true`, `/equipo/jig/crudo/`)
	// La ruta de antes que mande el navegador no cuenta.
	if b := expect(t, e.get(t, url+"img/a.png&antes=../../fuera.png"), 200, `"before":{`); strings.Contains(b, "fuera.png") {
		t.Errorf("la ruta de antes la decide el servidor: %s", b)
	}
	expect(t, e.get(t, url+"img/nada.png"), 404)
	for _, bad := range []string{"notas.txt", "", "../a.png"} {
		expect(t, e.get(t, url+bad), 400)
	}
}
