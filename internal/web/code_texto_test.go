package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestQuienPusoUnTexto(t *testing.T) {
	e := newCodeEnv(t)
	// El jig de juguete da el mismo diff en los tres cambios: «x()» entra con cada uno.
	expect(t, e.get(t, "/equipo/jig/quien-puso?q=x%28%29"), http.StatusOK,
		"Lo añadió", "<mark>x()</mark>", `href="/equipo/jig/cambio/3"`, "A llama a x", "3 cambios mirados")
	expect(t, e.get(t, "/equipo/jig/quien-puso/@2?q=x%28%29&ruta=a.go"), http.StatusOK, "<mark>x()</mark>", `value="a.go"`)
	// Lo que ya no está se busca igual, y sin resultados se dice (el jig de juguete no filtra su diff por ruta).
	expect(t, e.get(t, "/equipo/jig/quien-puso?q=zznoestaba&ruta=borrado"), http.StatusOK, "Ninguno de los cambios mirados")
	expect(t, e.get(t, "/equipo/jig/quien-puso"), http.StatusOK, "Escribe un texto")
	expect(t, e.get(t, "/equipo/jig/quien-puso?q=ab"), http.StatusBadRequest, "de 3 caracteres a 200 bytes")
	// Desde la historia se llega con su ruta.
	expect(t, e.get(t, "/equipo/jig/historia/a.go"), http.StatusOK, `href="/equipo/jig/quien-puso?ruta=a.go"`)
}

// Quien no puede leer el proyecto ve lo mismo que si no existiera: sin nombre, código ni motivos.
func TestQuienPusoUnTextoPorLector(t *testing.T) {
	e := newCodeEnv(t)
	ctx := context.Background()
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []store.CreateProjectParams{
		{OrgID: ajena.ID, Slug: "zzoculto", Name: "Zzsecreto", JigdProject: "zzoculto", Visibility: "private"},
		{OrgID: mustOrg(t, e).ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"},
	} {
		if _, err := e.q.CreateProject(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	w := e.get(t, "/zzajena/zzoculto/quien-puso?q=x%28%29")
	if b := body(w); w.Code != http.StatusNotFound || strings.Contains(b, "Zzsecreto") || strings.Contains(b, "A llama a x") || strings.Contains(b, "hlin-") {
		t.Errorf("privado ajeno: %d\n%s", w.Code, b)
	}
	expect(t, e.get(t, "/equipo/cerrado/quien-puso?q=x%28%29"), http.StatusOK, "A llama a x") // la dueña sí
	w = e.anon(t, "/equipo/cerrado/quien-puso?q=x%28%29")
	if b := body(w); w.Code != http.StatusNotFound || strings.Contains(b, "A llama a x") || strings.Contains(b, "hlin-") {
		t.Errorf("sin sesión en privado: %d\n%s", w.Code, b)
	}
}
