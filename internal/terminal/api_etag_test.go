package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «api --ver-etag» da el ETag de la lectura y «--si-etag» lo manda como condición.
func TestAPIDirectaConETag(t *testing.T) {
	var condicion string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			condicion = r.Header.Get("If-Match")
		}
		w.Header().Set("ETag", `"abc"`)
		w.Write([]byte(`{}`))
	}))
	defer ts.Close()
	dir := conSesion(t, ts.URL)
	code, _, errs := correr(dir, "api", "/projects/a/b/issues/1", "--ver-etag")
	if code != 0 || !strings.Contains(errs, `ETag: "abc"`) {
		t.Fatalf("leer: %d %s", code, errs)
	}
	code, _, errs = correr(dir, "api", "/projects/a/b/issues/1", "--metodo", "PATCH", "--datos", `{}`, "--si-etag", `"abc"`)
	if code != 0 || condicion != `"abc"` {
		t.Fatalf("cambiar: %d %q %s", code, condicion, errs)
	}
	if code, _, _ := correr(dir, "api", "/projects/a/b/issues/1", "--si-etag", `"abc"`); code != salidaUso {
		t.Errorf("--si-etag al leer: %d", code)
	}
}
