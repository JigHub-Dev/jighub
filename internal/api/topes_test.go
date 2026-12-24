package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBounded(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/projects?q="+strings.Repeat("a", maxQuery), nil)
	if _, _, ok := bounded(w, r); ok || w.Code != http.StatusRequestURITooLong {
		t.Fatalf("consulta larga: ok=%v código %d", ok, w.Code)
	}
	for _, path := range []string{"/api/v1/projects?q=a%00b", "/api/v1/projects/o/p/labels/a%00b"} {
		w = httptest.NewRecorder()
		if _, _, ok := bounded(w, httptest.NewRequest(http.MethodGet, path, nil)); ok || w.Code != http.StatusBadRequest {
			t.Fatalf("NUL en %s: ok=%v código %d", path, ok, w.Code)
		}
	}
	r, cancel, ok := bounded(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/projects?limit=5", nil))
	if !ok {
		t.Fatal("una consulta normal debe pasar")
	}
	defer cancel()
	if _, has := r.Context().Deadline(); !has {
		t.Fatal("la petición debe llevar plazo")
	}
}
