package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscusionTrasladar(t *testing.T) {
	var pide, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pide, cuerpo = r.Method+" "+r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"org":"o","project":"q","number":4,"url":"https://ejemplo/4","carried_comments":2,"lost_labels":["bug"]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "discusion", "trasladar", "o/p", "7", "q", "--publicar")
	if code != 0 || pide != "POST /api/v1/projects/o/p/discussions/7/transfer" || !strings.Contains(out, "#4 (2 respuestas)") || !strings.Contains(out, "bug") {
		t.Fatalf("trasladar: %d %q %q %q", code, out, errs, pide)
	}
	if !strings.Contains(cuerpo, `"confirm_visibility":true`) || !strings.Contains(cuerpo, `"project":"q"`) {
		t.Fatalf("cuerpo: %s", cuerpo)
	}
}
