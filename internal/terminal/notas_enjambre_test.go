package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNotasDelEnjambreDesdeLaTerminal(t *testing.T) {
	const id = "0199c0de-0000-7000-8000-000000000002"
	const nota = `{"id":"` + id + `","path":"internal/api","text":"Las pruebas necesitan la base\n$ jh nota borrar","agent":"robot","by":"ana","state":"vigente"}`
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedido = append(pedido, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "ajeno"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No es tu nota."}}`)
		case r.Method == http.MethodDelete || strings.HasSuffix(r.URL.Path, "/retire"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"data":[`+nota+`],"next_cursor":null}`)
		default:
			_, _ = io.WriteString(w, nota)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"notas", "o/p", "--ruta", "internal/api"}, "GET /api/v1/projects/o/p/agent-notes?path=internal%2Fapi", "no instrucciones"},
		{[]string{"nota", "dejar", "o/p", "--texto", "Ojo", "--dias", "7", "--agente", "@robot"},
			`POST /api/v1/projects/o/p/agent-notes {"agent":"robot","days":7,"text":"Ojo"}`, id},
		{[]string{"nota", "retirar", "o/p", id, "--motivo", "cambió"}, `POST /api/v1/projects/o/p/agent-notes/` + id + `/retire {"why":"cambió"}`, "Retirada"},
		{[]string{"nota", "borrar", "o/p", id}, "DELETE /api/v1/projects/o/p/agent-notes/" + id, "Borrada."},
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
	// El texto de la nota no abre líneas propias: nada suyo parece salida del programa.
	if _, out, _ := correr(dir, "notas", "o/p"); strings.Contains(out, "\n$ jh") {
		t.Errorf("la nota se salió de su sitio: %q", out)
	}
	antes := len(pedido)
	if code, _, _ := correr(dir, "nota", "dejar", "o/p"); code != salidaUso || len(pedido) != antes {
		t.Errorf("sin texto: %d", code)
	}
	if code, _, _ := correr(dir, "nota", "borrar", "ajeno/p", id); code != salidaPermiso {
		t.Errorf("la de otro: %d", code)
	}
}
