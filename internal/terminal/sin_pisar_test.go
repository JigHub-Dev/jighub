package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Leer enseña la marca y --visto la manda como If-Match; sin --visto se escribe como siempre.
func TestCambiarSinPisar(t *testing.T) {
	var condicion string
	cambio := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			condicion = r.Header.Get("If-Match")
			if cambio {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = io.WriteString(w, `{"error":{"code":"precondition_failed","message":"Cambió desde que lo leíste."}}`)
				return
			}
		}
		w.Header().Set("ETag", `W/"abc"`) // como llega comprimida
		_, _ = io.WriteString(w, `{"description":"d","topics":[],"homepage":"","listed":false}`)
	}))
	defer ts.Close()
	dir := conSesion(t, ts.URL)
	code, out, errs := correr(dir, "proyecto", "presentacion", "a/b")
	if code != 0 || !strings.Contains(out, "--visto abc\n") {
		t.Fatalf("leer: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(dir, "proyecto", "presentacion", "a/b", "--json")
	if code != 0 || strings.Contains(out, "--visto") || !strings.Contains(errs, "--visto abc") {
		t.Fatalf("leer en JSON: %d %q %q", code, out, errs)
	}
	code, _, errs = correr(dir, "proyecto", "presentacion", "a/b", "--descripcion", "x", "--visto", "abc")
	if code != 0 || condicion != `"abc"` {
		t.Fatalf("con marca: %d %q %s", code, condicion, errs)
	}
	code, _, errs = correr(dir, "proyecto", "presentacion", "a/b", "--descripcion", "x")
	if code != 0 || condicion != "" {
		t.Fatalf("sin marca: %d %q %s", code, condicion, errs)
	}
	cambio = true
	code, _, errs = correr(dir, "proyecto", "presentacion", "a/b", "--descripcion", "x", "--visto", "abc")
	if code == 0 || !strings.Contains(errs, "repite el cambio sobre lo de ahora") {
		t.Fatalf("ya es otra: %d %s", code, errs)
	}
	if code, _, _ := correr(dir, "proyecto", "presentacion", "a/b", "--visto", "abc"); code != salidaUso {
		t.Errorf("--visto sin cambios: %d", code)
	}
}

// Las listas que se sustituyen enteras: lo que la orden lee para armar lo que escribe va como condición; con --visto, la marca
// de quien llama.
func TestSustituirUnaListaSinPisar(t *testing.T) {
	var condicion string
	cambio := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			condicion = r.Header.Get("If-Match")
			if cambio {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = io.WriteString(w, `{"error":{"code":"precondition_failed","message":"Cambió desde que lo leíste."}}`)
				return
			}
		}
		w.Header().Set("ETag", `"abc"`)
		_, _ = io.WriteString(w, `{"patterns":["v*"],"sections":[],"exclude":[],"default":true}`)
	}))
	defer ts.Close()
	dir := conSesion(t, ts.URL)
	for _, c := range []struct{ leer, cambiar []string }{
		{[]string{"proyecto", "marcadores-protegidos", "a/b"}, []string{"proyecto", "marcadores-protegidos", "a/b", "--poner", "r*"}},
		{[]string{"version", "ajustes-notas", "a/b"}, []string{"version", "ajustes-notas", "a/b", "--excluir", "interno"}},
		{[]string{"analisis", "ajustes", "a/b"}, []string{"analisis", "ajustes", "a/b", "--cobertura", "50"}},
	} {
		cambio = false
		if code, out, errs := correr(dir, c.leer...); code != 0 || !strings.Contains(out, "--visto abc\n") {
			t.Errorf("%v: %d %q %s", c.leer, code, out, errs)
		}
		if code, _, errs := correr(dir, c.cambiar...); code != 0 || condicion != `"abc"` {
			t.Errorf("%v: %d %q %s", c.cambiar, code, condicion, errs)
		}
		if code, _, errs := correr(dir, append(c.cambiar, "--visto", "mia")...); code != 0 || condicion != `"mia"` {
			t.Errorf("%v con --visto: %d %q %s", c.cambiar, code, condicion, errs)
		}
		cambio = true
		if code, _, errs := correr(dir, c.cambiar...); code == 0 || !strings.Contains(errs, "Vuelve a leerlo") {
			t.Errorf("%v con otra lista: %d %s", c.cambiar, code, errs)
		}
	}
}
