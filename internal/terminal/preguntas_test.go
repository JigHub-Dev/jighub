package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreguntarDesdeLaTerminal(t *testing.T) {
	const id = "0199c0de-0000-7000-8000-000000000001"
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedido = append(pedido, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "ajeno"):
			// Un agente sin permiso en ese proyecto, o de otro dueño.
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No puedes preguntar aquí."}}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = io.WriteString(w, `{"id":"`+id+`","agent":"robot","question":"Que base uso","options":["a","b"],"state":"answered","answer":"la b"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"preguntar", "o/p", "--texto", "Que base uso", "--opciones", "a,b", "--issue", "#4", "--parado"},
			`POST /api/v1/projects/o/p/questions {"blocked":true,"issue":4,"options":["a","b"],"question":"Que base uso"}`, "esperar respuesta o/p " + id},
		{[]string{"preguntar", "o/p", "--texto", "Que base uso", "--si-nadie", "uso la a", "--minutos", "30"},
			`POST /api/v1/projects/o/p/questions {"if_no_answer":"uso la a","question":"Que base uso","wait_minutes":30}`, "esperar respuesta o/p " + id},
		{[]string{"pregunta", "ver", "o/p", id}, "GET /api/v1/projects/o/p/questions/" + id, "la b"},
		{[]string{"pregunta", "retirar", "o/p", id, "--agente", "@robot"}, "DELETE /api/v1/projects/o/p/questions/" + id + "?agent=robot", "Retirada."},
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
	antes := len(pedido)
	if code, _, _ := correr(dir, "preguntar", "o/p"); code != salidaUso || len(pedido) != antes {
		t.Errorf("sin texto: %d", code)
	}
	if code, _, _ := correr(dir, "preguntar", "ajeno/p", "--texto", "x"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
}

func TestBuscarPreguntasDesdeLaTerminal(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"org":"o","project":"p","id":"abc","agent":"claude-1","question":"¿Qué base?","state":"answered","answer":"La de siempre."}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "buscar-preguntas", "base", "--estado", "answered", "--proyecto", "o/p")
	if code != 0 || pedido != "/api/v1/search/questions?project=o%2Fp&q=base&state=answered" {
		t.Fatalf("%d %q %s", code, pedido, errs)
	}
	for _, quiero := range []string{"o/p", "¿Qué base?", "La de siempre."} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %s", quiero, out)
		}
	}
}
