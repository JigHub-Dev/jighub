package web_test

import "testing"

// El editor de la web no guarda algo que parece una clave sin que se confirme, como la subida y la API.
func TestElEditorDetieneUnaClave(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	con := "package a\n\nconst k = \"" + "AKIA" + "Q7RXM2PL9KD4WZTN" + "\"\n"
	f := edForm("guardar", 2, edHash(edA2), "a.go", "a.go", con, "una clave")
	expect(t, e.postForm(t, "/equipo/jig/editar", f), 422, "parece una clave", `name="secreto" value="a.go"`)
	if n := toy.lands(); n != 0 {
		t.Fatalf("no debe llegar a jig: %d land", n)
	}
	f.Set("secreto", "a.go")
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", f), "/equipo/jig/cambio/3")
}
