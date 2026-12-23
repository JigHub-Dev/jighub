package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuienDiceTusOrganizaciones(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"handle":"ana","kind":"user","orgs":[{"slug":"acme","role":"maintainer"},{"slug":"ana","role":"owner"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "quien")
	if code != 0 || !strings.Contains(out, "Organizaciones: acme (maintainer [Mantenedor]), ana (owner [Dueño])") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}
