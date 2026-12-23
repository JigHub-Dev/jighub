package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuditoria(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.URL.RequestURI())
		if strings.HasSuffix(r.URL.Path, "/export") {
			_, _ = w.Write([]byte("{\"id\":1}\n"))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"at":"2026-12-22T10:00:00Z","actor":"ana","actor_kind":"person","action":"org.member.added",
			"resource_kind":"user","resource_id":"beto","result":"denied","ip":"198.51.100.3","detail":{"rol":"owner"}}],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "auditoria", "ver", "acme", "--actor", "@ana", "--resultado", "denegado")
	if code != 0 || !strings.Contains(out, "org.member.added") || !strings.Contains(out, `{"rol":"owner"}`) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, out, errs := correr(dir, "auditoria", "exportar", "acme", "--desde", "2026-12-01"); code != 0 || !strings.HasPrefix(out, `{"id":1}`) {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	want := []string{"/api/v1/orgs/acme/audit-log?actor=ana&result=denied", "/api/v1/orgs/acme/audit-log/export?format=jsonl&from=2026-12-01"}
	if strings.Join(pedidas, " ") != strings.Join(want, " ") {
		t.Errorf("pidió %v", pedidas)
	}
}
