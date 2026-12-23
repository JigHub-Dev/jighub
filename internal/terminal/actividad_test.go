package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActividadYMetadatosDeUnCambio(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedido = append(pedido, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method != http.MethodGet && strings.Contains(r.URL.Path, "ajeno"):
			// Un agente sin permiso de entrar cambios en ese proyecto.
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No puedes."}}`)
		case strings.HasSuffix(r.URL.Path, "/events"):
			_, _ = io.WriteString(w, `{"data":[{"type":"land","actor":"robot","tx":7,"title":"Portada","created_at":"2026-12-22T10:00:00Z"}],"next_cursor":"c2"}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"tx":7,"labels":[{"name":"fallo"}]}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"actividad", "o/p", "--cursor", "c1", "--limite", "5"}, "GET /api/v1/projects/o/p/events?cursor=c1&limit=5", "Para seguir: --cursor c2"},
		{[]string{"actividad", "o/p", "--desde-ahora"}, "GET /api/v1/projects/o/p/events?start=now", "land  @robot  @7  Portada"},
		{[]string{"cambio", "etiquetas", "o/p", "@7", "--quitar", "duda"}, "GET /api/v1/projects/o/p/changes/7", "fallo"},
		{[]string{"cambio", "describir", "o/p", "@7", "--texto", "Largo"}, `PUT /api/v1/projects/o/p/changes/7/description {"body":"Largo"}`, "guardada"},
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
	if code, _, _ := correr(dir, "cambio", "describir", "ajeno/p", "@7", "--texto", "x"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
	if code, _, _ := correr(dir, "cambio", "etiquetas", "o/p", "@7"); code != salidaUso {
		t.Errorf("sin lista: %d", code)
	}
}
