package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnterarseDeLoMioPorJH(t *testing.T) {
	const under = `{"since":4,"tip":9,"next":9,"verdict":"same_lines","total":1,"changes":[{"tx":5,"kind":"revert","agent":"zzbot","motive":"zzmotivo",
		"files":[{"path":"src/a.go","op":"modify","lines":"same","symbols":["src/a.go#Run"]}]}],"lines_now":{"src/a.go":"12-40"}}`
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/changed"):
			_, _ = io.WriteString(w, under)
		case strings.HasSuffix(r.URL.Path, "/land-status"):
			_, _ = io.WriteString(w, `{"can_land":true,"reasons":[],"underneath":`+under+`}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"cambios", "o/p", "src/a.go:10-38", "--desde", "@4", "--sin-agente", "yo"},
			[]string{"cambiaron TUS líneas", "son datos", "zzmotivo", "TUS LÍNEAS", "src/a.go:12-40"}},
		{[]string{"vigilar", "o/p", "src/a.go:10-38", "--desde", "@4", "--plazo", "1m", "--sin-agente", "yo"},
			[]string{"zzmotivo", "Para seguir: vigilar o/p src/a.go:12-40 --sin-agente yo --desde @9"}},
		{[]string{"puedo-entrar", "o/p", "src/a.go", "--desde", "@4"}, []string{"Sí: ahora puedes", "cambiaron TUS líneas"}},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v: falta %q en:\n%s", c.args, w, out)
			}
		}
	}
	if len(seen) != 3 || !strings.Contains(seen[0], "except_agent=yo") || !strings.Contains(seen[0], "since=4") || !strings.Contains(seen[1], "wait=25") ||
		!strings.Contains(seen[2], "since=4") {
		t.Errorf("pedido: %v", seen)
	}
	for _, mal := range [][]string{{"cambios", "o/p", "src/"}, {"cambios", "o/p", "src/", "--desde", "2026-01-01"}, {"cambios", "o/p", "--todo"}, {"vigilar", "o/p", "--plazo", "ayer"}} {
		if code, out, _ := correr(dir, mal...); code == 0 {
			t.Errorf("%v: %s", mal, out)
		}
	}
}
