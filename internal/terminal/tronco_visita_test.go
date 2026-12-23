package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEsperarRutaYNovedadesDelTronco(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/projects/a/b/changes":
			_, _ = w.Write([]byte(`{"data":[{"tx":9,"kind":"land","agent":"zzbot","motive":"zzmotivo"},{"tx":3,"kind":"land","agent":"x","motive":"viejo"}]}`))
		case "/api/v1/projects/a/b/trunk/visit":
			_, _ = w.Write([]byte(`{"last_seen_at":"2026-12-20T10:00:00Z","new_changes":1,"changes":[{"tx":9,"kind":"revert","agent":"zzbot","motive":"zzmotivo"}],"compare_url":"u"}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "esperar", "ruta", "a/b", "src/", "--desde", "@5")
	if code != 0 || !strings.Contains(out, "@9 zzbot: zzmotivo") || strings.Contains(out, "viejo") || !strings.Contains(out, "--desde @9") {
		t.Errorf("esperar ruta: %d %q %q", code, out, errs)
	}
	pedido = nil
	code, out, errs = correr(conSesion(t, srv.URL), "tronco", "novedades", "a/b", "--visto")
	if code != 0 || !strings.Contains(out, "@9 [reversión] zzbot: zzmotivo") {
		t.Errorf("novedades: %d %q %q", code, out, errs)
	}
	if len(pedido) != 2 || pedido[1] != "POST /api/v1/projects/a/b/trunk/visit" {
		t.Errorf("pidió %v", pedido)
	}
}
