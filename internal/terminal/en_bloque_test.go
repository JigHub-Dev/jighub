package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSinHacer(t *testing.T) {
	for datos, quiere := range map[string]int{
		`{"done":[1],"failed":[]}`:                                       0,
		`{"failed":[{"number":1},{"number":2}]}`:                         2,
		`{"retried":1,"failed":3}`:                                       3,
		`{"applied":false,"results":[{"error":"x"},{"done":false}]}`:     0,
		`{"applied":true,"results":[{"done":true},{"done":false}]}`:      1,
		`{"applied":true,"results":[{"failed":["a"]},{"error":"x"},{}]}`: 2,
		`no es JSON`: 0,
	} {
		if n := sinHacer([]byte(datos)); n != quiere {
			t.Errorf("%s: %d, no %d", datos, n, quiere)
		}
	}
}

// Con --json la respuesta sale entera por la salida y el código dice que no se hizo todo.
func TestEnBloqueConJSONNoSaleBien(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"done":[],"failed":[{"id":"15","message":"No tienes ese aviso."}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "aviso", "hecho", "12,15", "--json")
	if code != salidaOtro || !strings.Contains(out, `"failed"`) || !strings.Contains(errs, "Quedaron sin hacer: 1") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}
