package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestCompararImagenesDeUnCambio(t *testing.T) {
	pngB, _, _ := rasters(t)
	e := newVisoresEnv(t, map[string][]byte{
		"img/a.png":  pngB,
		"img/no.png": []byte("hola"),
		"logo.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 12"></svg>`),
	})
	const cambio = "/equipo/jig/cambio/1/diff.json?imagen=1&archivo="

	// En @1 todo es nuevo: no hay «antes», y la de ahora sale de la ruta cruda.
	b := expect(t, e.get(t, cambio+"img/a.png"), 200, `"after":{"src":"/equipo/jig/crudo/`, `img/a.png?descargar=1"`, `"width":40`, `"height":30`)
	if strings.Contains(b, `"before"`) {
		t.Errorf("@1 no tiene versión anterior: %s", b)
	}
	// Con las dos versiones iguales se dice.
	expect(t, e.get(t, "/equipo/jig/cambio/2/diff.json?imagen=1&archivo=img/a.png"), 200, `"before":{`, `"after":{`, `"same":true`)
	expect(t, e.get(t, cambio+"logo.svg"), 200, `"width":24`, `"height":12`)
	if b := expect(t, e.get(t, cambio+"img/no.png"), 200, "no es una imagen"); strings.Contains(b, `"src"`) {
		t.Errorf("lo que no es imagen no se carga: %s", b)
	}
	expect(t, e.get(t, cambio+"img/nada.png"), 404)
	expect(t, e.get(t, cambio+"img/a.png&antes=../fuera.png"), 400)
	// Comparar usa la misma ruta del diff del rango.
	expect(t, e.get(t, "/equipo/jig/diff-rango/@0..@1?imagen=1&archivo=img/a.png"), 200, `"after":{`)

	// Lo privado no se asoma sin cuenta.
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	expect(t, e.get(t, cambio+"img/a.png"), 404)
}
