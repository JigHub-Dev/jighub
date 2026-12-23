package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuienPusoYQuienEsta(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/path-authors") {
			_, _ = io.WriteString(w, `{"authors":[{"agent":"robot","person":"ana","changes":3,"last_tx":9}],"looked":3,
				"intents":[{"agent":"codex","account":"beto","path":"src","note":"cobros","expires_at":"2026-12-23T10:00:00Z"}],
				"in_progress":[{"agent":"otro","base_tx":8,"total":2,"no_signal":true}],"in_progress_unlisted":["grande"],
				"recent":[{"tx":9,"agent":"robot","motive":"tope"}],"proposals":[{"number":4,"title":"Pagos","author":"beto","draft":true}],"proposals_total":1}`)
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
	code, out, errs = correr(conSesion(t, srv.URL), "quien-esta", "o/p", "src")
	if code != 0 {
		t.Fatalf("quien-esta: %d %s %s", code, out, errs)
	}
	for _, quiero := range []string{"robot (de ana)", "el último @9", "codex (cuenta beto)", "otro", "sin latido", "grande", "#4", "borrador", "Entró: @9"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("quien-esta no dice %q: %s", quiero, out)
		}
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

func TestVoyATocar(t *testing.T) {
	var pedido, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.Method + " " + r.URL.RequestURI()
		raw, _ := io.ReadAll(r.Body)
		cuerpo = string(raw)
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"intent":{"agent":"robot","path":"src","expires_at":"2026-12-23T10:00:00Z"},"others":[{"agent":"codex","path":"src/a.go","expires_at":"2026-12-23T09:00:00Z"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "voy-a-tocar", "o/p", "src", "--minutos", "30", "--nota", "cobros", "--agente", "robot")
	if code != 0 || !strings.Contains(out, "No bloquea") || !strings.Contains(out, "Antes avisó: codex") {
		t.Fatalf("voy-a-tocar: %d %s %s", code, out, errs)
	}
	if !strings.HasPrefix(pedido, "POST /api/v1/projects/o/p/path-intents") || !strings.Contains(cuerpo, `"minutes":30`) || !strings.Contains(cuerpo, `"note":"cobros"`) {
		t.Errorf("pedido: %s %s", pedido, cuerpo)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "voy-a-tocar", "o/p", "src", "--retirar")
	if code != 0 || !strings.HasPrefix(pedido, "DELETE /api/v1/projects/o/p/path-intents?path=src") || !strings.Contains(out, "Retirado") {
		t.Errorf("retirar: %d %s %s %s", code, pedido, out, errs)
	}
}
