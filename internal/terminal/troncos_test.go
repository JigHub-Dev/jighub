package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTroncosYLlevar(t *testing.T) {
	var pide, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pide, cuerpo = r.Method+" "+r.URL.EscapedPath(), string(b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/trunks"):
			_, _ = io.WriteString(w, `{"trunks":[{"name":"v1","state":"open","tip":3,"purpose":"mantenimiento"}],"open":2,"max":4}`)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/trunks/"):
			_, _ = io.WriteString(w, `{"trunk":{"name":"v1","state":"open","tip":3},"pending":[{"from":2,"to":3}],"pending_to":"principal","changes":[{"tx":3,"agent":"claude","motive":"arreglo"}]}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"targets":[{"trunk":"v1","versions":[{"tag":"v1.0"}],"as":0}],"versions_without_trunk":[]}`)
		case strings.HasSuffix(r.URL.Path, "/graft"):
			_, _ = io.WriteString(w, `{"tx":4,"clean":true}`)
		default:
			_, _ = io.WriteString(w, `{"name":"v1"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args       []string
		pide, sale string
	}{
		{[]string{"troncos", "o/p"}, "GET /api/v1/projects/o/p/trunks", "Abiertos: 2 de 4."},
		{[]string{"tronco", "ver", "o/p", "v1"}, "GET /api/v1/projects/o/p/trunks/v1", "Sin llevar a principal: @2..@3"},
		{[]string{"tronco", "crear", "o/p", "v1", "--proposito", "mantener 1.x", "--desde", "@2"}, "POST /api/v1/projects/o/p/trunks", "jig start"},
		{[]string{"tronco", "cerrar", "o/p", "propuesta/3", "--motivo", "ya"}, "POST /api/v1/projects/o/p/trunks/propuesta%2F3/close", "Cerrado"},
		{[]string{"cambio", "llevar", "o/p", "@7"}, "GET /api/v1/projects/o/p/changes/7/graft", "v1.0"},
		{[]string{"cambio", "llevar", "o/p", "7", "--a", "v1", "--motivo", "arreglo urgente"}, "POST /api/v1/projects/o/p/changes/7/graft", "como v1@4"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 || pide != c.pide || !strings.Contains(out, c.sale) {
			t.Fatalf("%v: %d %q %q %q %q", c.args, code, out, errs, pide, cuerpo)
		}
	}
	if code, out, errs := correr(dir, "cambio", "llevar", "o/p", "9,@7", "--a", "v1", "--motivo", "los dos"); code != 0 || pide != "POST /api/v1/projects/o/p/changes/9/graft" || !strings.Contains(out, "@7 entró") {
		t.Fatalf("varios: %d %q %q %q", code, out, errs, pide)
	}
	pide = ""
	for _, args := range [][]string{
		{"cambio", "llevar", "o/p", "7,9"},
		{"tronco", "crear", "o/p", "v2"},
		{"cambio", "llevar", "o/p", "7", "--a", "v1"},
		{"cambio", "llevar", "o/p", "7", "--ensayo"},
	} {
		if code, _, _ := correr(dir, args...); code != salidaUso || pide != "" {
			t.Fatalf("%v: %d %q", args, code, pide)
		}
	}
}
