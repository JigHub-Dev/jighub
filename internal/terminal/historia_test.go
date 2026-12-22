package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuienPusoYAutores(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/path-authors") {
			_, _ = io.WriteString(w, `{"authors":[{"agent":"robot","person":"ana","changes":3,"last_tx":9}],"looked":3}`)
			return
		}
		_, _ = io.WriteString(w, `{"changes":[{"tx":7,"agent":"robot","motive":"quita x","effect":"removed","files":[{"path":"a.go"}]}],"why":"","next":{"ref":4,"path":""}}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "quien-puso", "o/p", "x()", "--desde", "@8")
	if code != 0 || !strings.Contains(out, "@7") || !strings.Contains(out, "lo quitó") || !strings.Contains(out, "Para seguir: --desde @4") {
		t.Fatalf("quien-puso: %d %s %s", code, out, errs)
	}
	if !strings.Contains(pedido, "/projects/o/p/text-history?") || !strings.Contains(pedido, "ref=8") {
		t.Errorf("pedido: %s", pedido)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "autores", "o/p", "src")
	if code != 0 || !strings.Contains(out, "robot (de ana)") || !strings.Contains(out, "el último @9") {
		t.Fatalf("autores: %d %s %s", code, out, errs)
	}
}

func TestLineasYBuscarCambios(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/line-history") {
			_, _ = io.WriteString(w, `{"changes":[{"tx":5,"agent":"robot","motive":"tope","path":"a.go","from":2,"to":3,"rows":[{"kind":"add","text":"\tx := 1"}]}],"why":"","next":{"ref":3,"path":"a.go","lines":"2-2"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"projects":[{"org":"o","project":"p","changes":[{"tx":8,"agent":"robot","motive":"tope","in_notes":true}],"older":4}],"matches":1}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "lineas", "o/p", "a.go", "2-3")
	if code != 0 || !strings.Contains(out, "a.go:2-3") || !strings.Contains(out, "x := 1") || !strings.Contains(out, "lineas o/p a.go 2-2 --desde @3") {
		t.Fatalf("lineas: %d %s %s", code, out, errs)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "buscar-cambios", "tope")
	if code != 0 || !strings.Contains(out, "coincide en las notas") || !strings.Contains(out, "antes:@4") {
		t.Fatalf("buscar-cambios: %d %s %s", code, out, errs)
	}
}
