package migrate

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// De una versión de GitLab solo son adjuntos los archivos subidos al propio proyecto: los demás enlaces quedan en las notas.
func TestGitLabReleaseAssets(t *testing.T) {
	f := newGLFake(t)
	f.routes[""] = func(w http.ResponseWriter, _ *http.Request) {
		glJSON(w, map[string]any{"id": 42, "path_with_namespace": glTestPath})
	}
	secret := strings.Repeat("ab", 16)
	f.routes["/releases"] = func(w http.ResponseWriter, _ *http.Request) {
		glJSON(w, []map[string]any{{"tag_name": "v1", "name": "v1", "description": "Notas", "released_at": "2024-01-01T00:00:00Z",
			"commit": map[string]any{"id": strings.Repeat("a", 40)},
			"assets": map[string]any{"links": []map[string]any{
				{"name": "Binario", "url": f.srv.URL + "/" + glTestPath + "/uploads/" + secret + "/app.bin"},
				{"name": "Otro", "url": f.srv.URL + "/-/project/42/uploads/" + secret + "/otro.bin"},
				{"name": "Fuera [1]", "url": "https://descargas.example/app (1).zip"},
				{"name": "raro", "url": "javascript:alert(1)"},
			}}}})
	}
	var got []Release
	if err := f.provider(t, glTestToken).Releases(context.Background(), func(r Release) error { got = append(got, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Files) != 2 {
		t.Fatalf("versiones: %+v", got)
	}
	a, b := got[0].Files[0], got[0].Files[1]
	if a.ID != secret+"/app.bin" || a.Name != "app.bin" || !a.NoSize || b.ID != secret+"/otro.bin" {
		t.Fatalf("adjuntos: %+v", got[0].Files)
	}
	body := got[0].Body
	if !strings.Contains(body, `- [Fuera \[1\]](https://descargas.example/app%20%281%29.zip)`) || strings.Contains(body, "javascript:") ||
		strings.Contains(body, "/uploads/") || !strings.Contains(body, "no se copiaron: 1.") {
		t.Fatalf("notas: %q", body)
	}
}
