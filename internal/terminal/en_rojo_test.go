package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenEnRojo(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.URL.RequestURI())
		_, _ = w.Write([]byte(`{"data":[{"project":"acme/web","red_since":"2026-12-20T08:30:00Z","tip":12,"green_tip":9}],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "en-rojo", "--org", "acme")
	if code != 0 || !strings.Contains(out, "acme/web") || !strings.Contains(out, "probado hasta @12") || !strings.Contains(out, "último verde @9") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if len(pedidas) != 1 || pedidas[0] != "/api/v1/user/red-projects?org=acme" {
		t.Errorf("pidió %v", pedidas)
	}
}
