package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestActividadDeUnAgente(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/summary") {
			_, _ = io.WriteString(w, `{"agent":"robot","from":"2026-12-15T00:00:00Z","until":"2026-12-22T00:00:00Z","total":2,"kinds":[{"name":"cambio","count":2}],"projects":[{"name":"o/p","count":2}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"at":"2026-12-22T10:00:00Z","kind":"cambio","project":"o/p","ref":"@7","title":"Portada"}],"next_cursor":null}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"agente", "actividad", "@robot", "--desde", "2026-12-01", "--proyecto", "o/p"}, "GET /api/v1/agents/robot/activity?from=2026-12-01&project=o%2Fp", "o/p  @7  Portada"},
		{[]string{"agente", "resumen", "robot", "--dias", "7", "--org", "o"}, "GET /api/v1/agents/robot/activity/summary?days=7&org=o", "Acciones: 2"},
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
}
