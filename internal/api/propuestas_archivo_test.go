package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// unArchivo es apiJig con un archivo en el tronco, para proponer borrarlo o moverlo.
type unArchivo struct{ *apiJig }

func (unArchivo) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	if path == "viejo.txt" {
		return []byte("antes\n"), jigd.CatInfo{}, nil
	}
	return nil, jigd.CatInfo{}, &jigd.Error{Op: "cat", Code: "NotFound", Message: "no existe"}
}

func TestPropuestaArchivoComoQueda(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, unArchivo{&apiJig{}}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	base := "/api/v1/projects/acme/abierto/proposals"
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)

	if code, o, _ := f.send("POST", base, tok, `{"title":"Guía","base_tx":1,"files":[{"path":"docs/guia.md","content":"# Guía <b>\n"},{"path":"bin/x","content_base64":"AAH/"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/file?path=docs/guia.md", tok)
	if code != 200 || o["content"] != "# Guía <b>\n" || o["encoding"] != "utf-8" || o["op"] != "add" || o["version"] != float64(1) || o["base_tx"] != float64(1) {
		t.Fatalf("texto: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/1/file?path=bin/x", tok); code != 200 || o["content"] != "AAH/" || o["encoding"] != "base64" || o["size"] != float64(3) {
		t.Fatalf("binario: %d %v", code, o)
	}
	req := httptest.NewRequest("GET", base+"/1/file?path=docs/guia.md&format=raw", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Body.String() != "# Guía <b>\n" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("raw: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	for url, want := range map[string]int{"/1/file?path=otro.txt": 404, "/1/file?path=../x": 400, "/1/file": 400, "/9/file?path=docs/guia.md": 404} {
		if code, o, _, _ := f.get(base+url, tok); code != want {
			t.Errorf("%s: %d %v", url, code, o)
		}
	}
	// Como «Archivo entero» en la web, pide identificarse aunque el proyecto sea público.
	if code, o, _, _ := f.get(base+"/1/file?path=docs/guia.md", ""); code != 401 {
		t.Fatalf("sin token: %d %v", code, o)
	}

	// Lo borrado y lo movido no tienen contenido en la ruta de antes, y se dice.
	if code, o, _ := f.send("POST", base, tok, `{"title":"Borra","base_tx":1,"files":[{"path":"viejo.txt","delete":true}]}`); code != 201 {
		t.Fatalf("borrar: %d %v", code, o)
	}
	code, o, _, _ = f.get(base+"/2/file?path=viejo.txt", tok)
	if code != 404 || !strings.Contains(o["error"].(map[string]any)["message"].(string), "borra") {
		t.Fatalf("borrado: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base, tok, `{"title":"Mueve","base_tx":1,"patch":"diff --git a/viejo.txt b/nuevo.txt\nsimilarity index 100%\nrename from viejo.txt\nrename to nuevo.txt\n"}`); code != 201 {
		t.Fatalf("mover: %d %v", code, o)
	}
	code, o, _, _ = f.get(base+"/3/file?path=viejo.txt", tok)
	if code != 404 || !strings.Contains(o["error"].(map[string]any)["message"].(string), "nuevo.txt") {
		t.Fatalf("nombre de antes: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/3/file?path=nuevo.txt", tok); code != 200 || o["content"] != "antes\n" || o["old_path"] != "viejo.txt" {
		t.Fatalf("nombre nuevo: %d %v", code, o)
	}

	// Quien no puede ver la propuesta tampoco lee sus archivos.
	priv := "/api/v1/projects/acme/cerrado/proposals"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	if code, o, _ := f.send("POST", priv, ana, `{"title":"Reservada","base_tx":1,"files":[{"path":"plan.md","content":"reservado\n"}]}`); code != 201 {
		t.Fatalf("crear en privado: %d %v", code, o)
	}
	if code, o, _, _ := f.get(priv+"/1/file?path=plan.md", ana); code != 200 {
		t.Fatalf("su autora: %d %v", code, o)
	}
	for quien, want := range map[string]int{tok: 404, "": 401} {
		if code, o, _, _ := f.get(priv+"/1/file?path=plan.md", quien); code != want || o["content"] != nil {
			t.Errorf("sin acceso: %d %v", code, o)
		}
	}
}
