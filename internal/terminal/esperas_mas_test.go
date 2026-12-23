package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEsperarVerdeYTarea(t *testing.T) {
	const id = "0199c0de-0000-7000-8000-000000000001"
	respuestas := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if s, ok := respuestas[r.URL.Path]; ok {
			_, _ = io.WriteString(w, s)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe o no tienes acceso."}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const base = "/api/v1/projects/o/p"
	respuestas[base+"/verification"] = `{"enabled":true,"status":"green","green":{"tx":9},"reverts":[{"tx":4,"revert_tx":5,"summary":"rompia"}]}`
	respuestas[base+"/task-runs/"+id] = `{"run":{"id":"` + id + `","task":"pruebas","tx":9,"state":"failed"}}`

	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"esperar", "verde", "o/p", "@9"}, salidaBien},
		{[]string{"esperar", "verde", "o/p", "@4"}, salidaRechazo},
		{[]string{"esperar", "verde", "o/p", "@12", "--max", "1ns"}, salidaPlazo},
		{[]string{"esperar", "tarea", "o/p", id}, salidaRechazo},
		{[]string{"esperar", "verde", "ajeno/p", "@9"}, salidaNoExiste},
	} {
		if code, out, errs := correr(dir, c.args...); code != c.code {
			t.Errorf("%v: %d, quería %d: %s %s", c.args, code, c.code, out, errs)
		}
	}
}
