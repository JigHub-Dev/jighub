package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEstadisticasRevision(t *testing.T) {
	var pedida string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedida = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"days":7,"totals":{"authors":"total","lands":{"entered":4,"unreviewed":3,"time_to_first_human_review":{"count":1,"median_seconds":3600}},"proposals":{}},"by_author":[],"skipped_rules":{"entered_without_check":2},"by_week":[{"since":"2026-12-16T00:00:00Z","opened":2,"time_to_merge":{"count":1,"median_seconds":60,"p90_seconds":120}}],"waiting":{"open":1,"on_agents":1,"proposals":[{"number":4,"title":"Precios","author":"ana","waiting_on":[{"role":"reviewer","who":"revisor-bot","kind":"agent","since":"2026-12-20T10:00:00Z"}]}]}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "estadisticas", "revision", "o/p", "--dias", "7")
	if code != 0 || !strings.Contains(out, "sin revisar 3") || !strings.Contains(out, "1h0m0s") || !strings.Contains(out, "sin check 2") {
		t.Errorf("revision: %d %s %s", code, out, errs)
	}
	for _, quiero := range []string{"p90 2m0s", "#4 Precios (de ana)", "revisión de revisor-bot (agente)"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %s", quiero, out)
		}
	}
	if pedida != "/api/v1/projects/o/p/stats/review?days=7" {
		t.Errorf("pidió %s", pedida)
	}
}
