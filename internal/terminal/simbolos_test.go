package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSimbolosDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		// Otro proyecto que el que responde por el agente no puede leer: el servidor contesta que no existe.
		if strings.Contains(r.URL.RequestURI(), "ajeno") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe ese proyecto o no tienes acceso."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"tx":7,"symbols":[{"name":"Run","kind":"func","path":"a.go","line":3,"scope":"S","sig":"func Run()"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args   []string
		quiero string
	}{
		{[]string{"simbolos", "o/p", "Ru", "--tipo", "func", "--lenguaje", "go", "--prefijo", "--cambio", "@7", "--limite", "5"}, "GET /api/v1/projects/o/p/symbols?kind=func&lang=go&limit=5&match=prefix&q=Ru&ref=7"},
		{[]string{"esquema", "o/p", "a.go"}, "GET /api/v1/projects/o/p/symbols/outline?path=a.go"},
		{[]string{"simbolo", "o/p", "Run", "--ruta", "a.go", "--sin-usos"}, "GET /api/v1/projects/o/p/symbols/definition?name=Run&path=a.go&references=false"},
		{[]string{"simbolo", "o/p", "Run", "--ruta", "a.go", "--linea", "3"}, "GET /api/v1/projects/o/p/symbols/definition?line=3&name=Run&path=a.go"},
		{[]string{"llamadas", "o/p", "Run", "--ruta", "a.go", "--linea", "3", "--a-que"}, "GET /api/v1/projects/o/p/symbols/calls?direction=callees&line=3&name=Run&path=a.go"},
		{[]string{"leer", "o/p", "a.go", "--simbolo", "S.Run", "--cambio", "@7"}, "GET /api/v1/projects/o/p/symbols/source?name=S.Run&path=a.go&ref=7"},
		{[]string{"definicion", "o/p", "a.go", "Run", "--linea", "3", "--cambio", "@7"}, "GET /api/v1/search/definition?line=3&name=Run&path=a.go&project=o%2Fp&ref=7"},
		{[]string{"afectados", "o/p", "--cambio", "@7", "--org", "o"}, "GET /api/v1/search/impact?change=7&org=o&project=o%2Fp"},
		{[]string{"afectados", "o/p", "--propuesta", "2", "--en", "o/q"}, "GET /api/v1/search/impact?in=o%2Fq&project=o%2Fp&proposal=2"},
		{[]string{"buscar-simbolos", "Run", "--org", "o", "--prefijo", "--tipo", "func"}, "GET /api/v1/search/symbols?kind=func&match=prefix&org=o&q=Run"},
		{[]string{"usos", "o/p", "Run", "--org", "o", "--en", "o/q", "--linea", "3"}, "GET /api/v1/search/uses?in=o%2Fq&line=3&name=Run&org=o&project=o%2Fp"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		if ultimo := pedido[len(pedido)-1]; ultimo != c.quiero {
			t.Errorf("%v pidió %s", c.args, ultimo)
		}
	}
	if _, out, _ := correr(dir, "simbolos", "o/p", "Run"); !strings.Contains(out, "a.go:3") || !strings.Contains(out, "S.Run") {
		t.Errorf("salida: %s", out)
	}
	for _, args := range [][]string{{"simbolos", "ajeno/p", "Run"}, {"esquema", "ajeno/p", "a.go"}, {"llamadas", "ajeno/p", "Run"}, {"leer", "ajeno/p", "a.go", "--simbolo", "Run"}, {"simbolo", "ajeno/p", "Run"}, {"usos", "ajeno/p", "Run"}, {"definicion", "ajeno/p", "a.go", "Run"}, {"afectados", "ajeno/p", "--cambio", "3"}} {
		if code, _, _ := correr(dir, args...); code != salidaNoExiste {
			t.Errorf("%v: %d", args, code)
		}
	}
}
