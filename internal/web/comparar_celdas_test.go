package web_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

func TestCompararPorCeldasDeUnCambio(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"datos/t.csv": []byte("id,nombre\n1,<b>pan</b>\n"),
		"nb.ipynb":    []byte(`{"nbformat":4,"nbformat_minor":5,"metadata":{},"cells":[{"cell_type":"code","source":"print(1)","execution_count":1,"outputs":[]}]}`),
		"a.go":        []byte("package a\n"),
	})
	const cambio = "/equipo/jig/cambio/1/diff.json?celdas=1&archivo="

	// En @1 todo es nuevo. El contenido viaja como texto de JSON, que escapa los «<».
	expect(t, e.get(t, cambio+"datos/t.csv"), 200, `"kind":"tabla"`, `"op":"add"`, `\u003cb\u003epan`)
	expect(t, e.get(t, cambio+"nb.ipynb"), 200, `"kind":"cuaderno"`, `print(1)`)
	expect(t, e.get(t, "/equipo/jig/diff-rango/@1..1?celdas=1&archivo=datos/t.csv"), 200, "mismo contenido")
	expect(t, e.get(t, "/equipo/jig/diff-rango/@0..@1?celdas=1&archivo=datos/t.csv"), 200, `"kind":"tabla"`)

	expect(t, e.get(t, cambio+"a.go"), 400)
	expect(t, e.get(t, cambio+"nada.csv"), 404)
	expect(t, e.get(t, cambio+"datos/t.csv&antes=../fuera.csv"), 400)
	// Un @N que no existe no se compara (ni se guarda como «todo quitado»).
	expect(t, e.get(t, "/equipo/jig/cambio/999/diff.json?celdas=1&archivo=datos/t.csv"), 404)

	// Lo privado no se asoma sin cuenta.
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	expect(t, e.get(t, cambio+"datos/t.csv"), 404)
}
