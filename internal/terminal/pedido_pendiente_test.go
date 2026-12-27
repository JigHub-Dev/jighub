package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «pedido ver» dice el reparo abierto en su cambio y las propuestas sin unir.
func TestPedidoVerDiceElReparoYLaPropuesta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/requests/1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"number":1,"title":"Exportar","status":"waiting_person","counts":{"total":1,"waiting_person":1},
			"tasks":[{"number":1,"title":"Exportar","state":"waiting_person","why":"concern"}],
			"changes":[{"tx":5,"motive":"fixes #1","verification":"green","open_concern":true,"seen":true}],
			"proposals":[{"number":3,"title":"Corrige el borde","tasks":[{"number":1}]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "pedido", "ver", "o/p", "1")
	for _, want := range []string{"tiene un reparo abierto", "probado en verde · con un reparo abierto", "Propuesta sin unir", "#3: Corrige el borde · dice arreglar"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("falta %q: %d %s %s", want, code, out, errs)
		}
	}
}
