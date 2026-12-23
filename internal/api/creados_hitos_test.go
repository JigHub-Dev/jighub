package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/labels"
)

// Crear un hito o una etiqueta devuelve su enlace web.
func TestCrearHitoYEtiquetaDevuelvenEnlace(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetTools(api.Tools{Labels: labels.New(f.q, conv.New(f.pool, f.q))}) // las rutas de etiquetas
	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)

	code, o, _ := f.send("POST", base+"/milestones", tok, `{"title":"Primero"}`)
	if code != 201 {
		t.Fatalf("hito: %d %v", code, o)
	}
	id, _ := o["id"].(string)
	url, _ := o["url"].(string)
	if id == "" || !strings.HasSuffix(url, "/acme/abierto/hitos/"+id) {
		t.Fatalf("id y url del hito: %v", o)
	}
	code, o, _ = f.send("POST", base+"/labels", tok, `{"name":"portada","color":"ff0000"}`)
	if code != 201 {
		t.Fatalf("etiqueta: %d %v", code, o)
	}
	if url, _ := o["url"].(string); !strings.HasSuffix(url, "/acme/abierto/etiquetas") {
		t.Fatalf("url de la etiqueta: %v", o)
	}
}
