package web_test

import "testing"

func TestVisorPieza(t *testing.T) {
	stl := "solid x\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 4 0 0\nvertex 0 5 6\nendloop\nendfacet\nendsolid x\n"
	e := newVisoresEnv(t, map[string][]byte{"cad/pieza.stl": []byte(stl), "cad/mal.stl": []byte("hola\n")})
	const url = "/equipo/jig/archivo/cad/pieza.stl"
	body := expect(t, e.get(t, url), 200, `class="pieza-t`, "1 triángulo", "4 × 5 × 6", "?angulo=arriba")
	mustNotContain(t, "sin estilos en línea", body, `style="`)
	expect(t, e.get(t, url+"?angulo=arriba"), 200, "vista Arriba")
	expect(t, e.get(t, url+"?angulo=%3Cx%3E"), 200, "vista Isométrica")
	expect(t, e.get(t, "/equipo/jig/archivo/cad/mal.stl"), 200, "No se puede dibujar", "hola")
}
