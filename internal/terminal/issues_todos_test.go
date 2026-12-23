package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenIssuesTodos(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.URL.Path+" "+r.URL.Query().Get("q"))
		_, _ = w.Write([]byte(`{"data":[{"org":"acme","project":"web","number":4,"title":"Se cae","state":"open","author":{"handle":"ana"},
			"due_on":"2026-12-01","overdue":true}],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "issues-todos", "is:open is:vencido", "--org", "acme")
	if code != 0 || !strings.Contains(out, "acme/web#4") || !strings.Contains(out, "vence 2026-12-01 (vencido)") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, _, errs := correr(dir, "issues-todos", "--org", "acme"); code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	want := []string{"/api/v1/issues is:open is:vencido org:acme", "/api/v1/issues is:open org:acme"}
	if strings.Join(pedidas, "|") != strings.Join(want, "|") {
		t.Errorf("pidió %v", pedidas)
	}
}
