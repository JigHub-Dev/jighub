package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSitioEncenderVerYApagar(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(b)))
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"enabled":true,"url":"https://web--acme.paginas.test","folder":"","publish":"tronco","published":12,"tip":12,"login_required":true,"problem":"no_index","detail":"En @12 la carpeta no tiene index.html."}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "sitio", "encender", "acme/web", "--carpeta", "", "--publicar", "tronco")
	if code != 0 || !strings.Contains(out, "https://web--acme.paginas.test") || !strings.Contains(out, "la raíz") {
		t.Fatalf("encender: %d %s %s", code, out, errs)
	}
	for _, want := range []string{"Sirve @12.", "no tiene index.html", "sesión de navegador"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	// Sin opciones no manda nada: la carpeta y el modo se quedan como estaban.
	if code, _, errs := correr(dir, "sitio", "encender", "acme/web"); code != 0 {
		t.Fatalf("encender sin opciones: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "sitio", "ver", "acme/web"); code != 0 {
		t.Fatalf("ver: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "sitio", "ver", "acme/web", "--en", "@4"); code != 0 {
		t.Fatalf("vista previa: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "sitio", "apagar", "acme/web"); code != 0 {
		t.Fatalf("apagar: %d %s", code, errs)
	}
	if code, _, _ := correr(dir, "sitio", "encender", "acme/web", "--publicar", "siempre"); code != salidaUso {
		t.Errorf("un modo que no existe: %d", code)
	}
	want := []string{
		`PUT /api/v1/projects/acme/web/site {"folder":"","publish":"tronco"}`,
		`PUT /api/v1/projects/acme/web/site {}`,
		`GET /api/v1/projects/acme/web/site`,
		`GET /api/v1/projects/acme/web/site?at=4`,
		`DELETE /api/v1/projects/acme/web/site`,
	}
	if strings.Join(pedido, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(pedido, "\n"))
	}
}

// El no del servidor (sin permiso, o el proyecto de otro) llega a quien usa jh con su código de salida.
func TestSitioSinPermisoONoEsTuyo(t *testing.T) {
	estado := http.StatusForbidden
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(estado)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"El token no permite esto."}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	if code, _, _ := correr(dir, "sitio", "encender", "acme/web"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
	estado = http.StatusNotFound
	if code, _, _ := correr(dir, "sitio", "encender", "otro/cerrado"); code != salidaNoExiste {
		t.Errorf("de otro dueño: %d", code)
	}
}
