package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCupoYVistasDeTablero(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/orgs/ajena/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe ese tablero o no tienes acceso."}}`)
		case strings.HasSuffix(r.URL.Path, "/rate_limit"):
			_, _ = io.WriteString(w, `{"resources":{"core":{"limit":600,"remaining":598,"reset":1800000000},"agent":{"limit":0}}}`)
		case strings.HasSuffix(r.URL.Path, "/schedule"):
			_, _ = io.WriteString(w, `{"items":[{"title":"Portada","project":"acme/web","number":3,"state":"open","ends_on":"2027-01-10"}],"milestones":[{"project":"acme/web","title":"v1","due_on":"2027-02-01","total":4,"closed":1}]}`)
		default:
			_, _ = io.WriteString(w, `{"label":"Persona","total_items":2,"closed_items":1,"rows":[{"label":"ana","open":1,"closed":1,"total":2}]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"cupo"}, "GET /api/v1/rate_limit", "quedan 598 de 600"},
		{[]string{"tablero", "cronograma", "acme", "2", "--fecha", "Entrega", "--limite", "200"}, "GET /api/v1/orgs/acme/boards/2/schedule?date=Entrega&limit=200", "2027-01-10  acme/web#3  abierto  Portada"},
		{[]string{"tablero", "graficas", "acme", "2", "--por", "persona"}, "GET /api/v1/orgs/acme/boards/2/charts?by=persona", "ana: 2 (abiertos 1, hechos 1)"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		if ultimo := pedido[len(pedido)-1]; ultimo != c.pide {
			t.Errorf("%v pidió %s", c.args, ultimo)
		}
		if !strings.Contains(out, c.quiero) {
			t.Errorf("%v: %q", c.args, out)
		}
	}
	if code, _, _ := correr(dir, "tablero", "graficas", "ajena", "2"); code != salidaNoExiste {
		t.Errorf("ajena: %d", code)
	}
}
