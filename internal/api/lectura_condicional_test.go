package api_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"jighub/internal/authz"
)

// Las lecturas de código contestan 304 a quien ya tiene la respuesta, y nunca a quien dejó de poder leer: el permiso va antes.
func TestLecturaCondicionalDeCodigoMiraElPermisoAntes(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.priv, 3)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	base := "/api/v1/projects/acme/cerrado"
	paths := []string{
		base + "/tree", base + "/tree?ref=3", base + "/file?path=main.go", base + "/file?path=main.go&ref=3",
		base + "/file?path=main.go&ref=3&format=raw", base + "/blame?path=main.go&ref=3",
	}
	ask := func(path, token, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w
	}
	tags := map[string]string{}
	for _, path := range paths {
		code, obj, _, h := f.get(path, ana)
		if code != 200 || h.Get("ETag") == "" {
			t.Fatalf("%s: %d %v %v", path, code, obj, h)
		}
		if cc := h.Get("Cache-Control"); cc != "private, no-cache" && cc != "private, no-store" {
			t.Errorf("%s: caché %q", path, cc)
		}
		tags[path] = h.Get("ETag")
		if w := ask(path, ana, tags[path]); w.Code != 304 || w.Body.Len() != 0 {
			t.Errorf("%s con su ETag: %d con %d bytes", path, w.Code, w.Body.Len())
		}
		// Sin token no hay proyecto, lleve el ETag que lleve.
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("If-None-Match", tags[path])
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != 404 {
			t.Errorf("%s sin token: %d", path, w.Code)
		}
	}
	list, err := f.tok.List(context.Background(), f.caller(f.ana), f.ana)
	if err != nil || len(list) == 0 {
		t.Fatalf("tokens: %v %v", list, err)
	}
	if err := f.tok.Revoke(context.Background(), f.caller(f.ana), list[0].ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if w := ask(path, ana, tags[path]); w.Code != 401 {
			t.Errorf("%s con el token revocado: %d", path, w.Code)
		}
	}
}
