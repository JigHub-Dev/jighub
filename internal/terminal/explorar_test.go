package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExplorarYParecidos(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"org":"acme","project":"web","description":"Una web","topics":["go"],"week":{"people":3,"reviewed":true}}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "explorar", "--orden", "semana", "--tema", "go", "--buscar", "web")
	if code != 0 || !strings.Contains(out, "acme/web") || !strings.Contains(out, "3 personas esta semana") || !strings.Contains(out, "revisado por alguien más") {
		t.Fatalf("explorar: %d %s %s", code, out, errs)
	}
	if code, _, errs := correr(dir, "parecidos", "acme/web"); code != 0 {
		t.Fatalf("parecidos: %d %s", code, errs)
	}
	if code, _, _ := correr(dir, "explorar", "--orden", "ruido"); code != salidaUso {
		t.Errorf("un orden que no existe: %d", code)
	}
	if code, _, errs := correr(dir, "explorar", "agentes", "--buscar", "bot"); code != 0 {
		t.Fatalf("agentes: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "para-empezar", "--personas", "--lenguaje", "Go"); code != 0 {
		t.Fatalf("para-empezar: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "para-empezar", "--proyecto", "acme/web"); code != 0 {
		t.Fatalf("para-empezar de un proyecto: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "explorar", "--licencia", "MIT", "--actividad", "30", "--verde", "--busca-ayuda"); code != 0 {
		t.Fatalf("explorar con filtros: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "explorar", "vista", "crear", "--nombre", "go", "--buscar", "lenguaje:go"); code != 0 {
		t.Fatalf("guardar una búsqueda de proyectos: %d %s", code, errs)
	}
	want := []string{"GET /api/v1/explore?orden=semana&q=web&tema=go", "GET /api/v1/projects/acme/web/similar", "GET /api/v1/explore/agents?q=bot", "GET /api/v1/starters?lenguaje=Go&para=personas", "GET /api/v1/starters?para=agentes&proyecto=acme%2Fweb",
		"GET /api/v1/explore?actividad=30&ayuda=1&licencia=MIT&verde=1", "POST /api/v1/user/issue-views"}
	if strings.Join(pedido, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(pedido, "\n"))
	}
}

func TestExplorarParaTi(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"org":"acme","project":"web","description":"Una web","topics":["go"],"reasons":["Del tema go, que sigues"]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "explorar", "para-ti")
	if code != 0 || !strings.Contains(out, "acme/web") || !strings.Contains(out, "Del tema go, que sigues.") {
		t.Fatalf("para-ti: %d %s %s", code, out, errs)
	}
	if len(pedido) != 1 || pedido[0] != "GET /api/v1/explore/for-you" {
		t.Errorf("pidió: %v", pedido)
	}
}

// Sin filtros, una lista vacía no es «con ese filtro no hay»: puede haber proyectos públicos que no pidieron salir.
func TestExplorarVacioSinFiltrosNoCulpaAUnFiltro(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{{"explorar"}, {"explorar", "--orden", "nuevos"}} {
		if _, out, errs := correr(dir, args...); !strings.Contains(out, "pidió salir en Explorar") {
			t.Errorf("%v: %s %s", args, out, errs)
		}
	}
	if _, out, errs := correr(dir, "explorar", "--tema", "go"); !strings.Contains(out, "con ese filtro") {
		t.Errorf("con filtro: %s %s", out, errs)
	}
}
