package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestCerrarConTextoComentaAntes(t *testing.T) {
	var hechas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		hechas = append(hechas, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v1/projects/o/p/")+" "+string(cuerpo))
		_, _ = io.WriteString(w, `{"number":3,"state":"closed"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, _, errs := correr(dir, "issue", "cerrar", "o/p", "3", "--texto", "hecho"); code != 0 {
		t.Fatalf("issue: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "propuesta", "cerrar", "o/p", "4", "--texto", "ya no"); code != 0 {
		t.Fatalf("propuesta: %d %s", code, errs)
	}
	want := []string{`POST issues/3/comments {"body":"hecho"}`, `PATCH issues/3 {"state":"closed"}`, `POST proposals/4/comments {"body":"ya no"}`, `POST proposals/4/close `}
	if !slices.Equal(hechas, want) {
		t.Fatalf("%q", hechas)
	}
}

func TestElAdjuntoSePideConUnPatron(t *testing.T) {
	for _, c := range []struct {
		pedido, nombre string
		casa           bool
	}{{"*.deb", "jh_1.0.deb", true}, {"jh", "jh", true}, {"a[1", "a[1", true}, {"*.deb", "jh.rpm", false}} {
		if casaNombre(c.pedido, c.nombre) != c.casa {
			t.Errorf("%+v", c)
		}
	}
}
