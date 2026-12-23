package api_test

import (
	"net/http/httptest"
	"testing"
)

// GET …/file da la suma de un archivo (format=sha256) y la manda con sus bytes (X-Checksum-Sha256).
func TestSumaDeUnArchivoPorAPI(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.pub, 3)
	// SHA-256 de «hola\n», lo que contesta el jigd de mentira.
	const sum = "133ee989293f92736301280c6f14c89d521200c17dcdcecca30cd20705332d44"
	ask := func(format string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/projects/acme/abierto/file?path=main.go&format="+format, nil))
		return w
	}
	if w := ask("sha256"); w.Code != 200 || w.Body.String() != sum+"  main.go\n" {
		t.Errorf("suma: %d %q", w.Code, w.Body.String())
	}
	if w := ask("raw"); w.Code != 200 || w.Header().Get("X-Checksum-Sha256") != sum {
		t.Errorf("cabecera: %d %q", w.Code, w.Header().Get("X-Checksum-Sha256"))
	}
}
