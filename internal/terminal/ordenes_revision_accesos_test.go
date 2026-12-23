package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRevisionDeAccesos(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedidas = append(pedidas, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		switch {
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"days":30,"remind":false,"credentials":[],
				"accounts":[{"key":"cuenta:x","kind":"cuenta","account":"ana","role":"lector"}]}`))
		case r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"applied":false,"results":[{"key":"cuenta:x","name":"@ana","detail":"Se retiraría."}]}`))
		default:
			_, _ = w.Write([]byte(`{"remind":false}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "accesos", "revisar", "acme", "--dias", "30")
	if code != 0 || !strings.Contains(out, "@ana") || !strings.Contains(out, "sin uso anotado") || !strings.Contains(out, "apagado") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	code, out, errs = correr(dir, "accesos", "retirar", "acme", "--claves", "cuenta:x")
	if code != 0 || !strings.Contains(out, "No se ha cambiado nada") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, out, errs = correr(dir, "accesos", "recordatorio", "acme", "--apagar"); code != 0 || !strings.Contains(out, "apagado") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, _, _ = correr(dir, "accesos", "recordatorio", "acme"); code != salidaUso {
		t.Errorf("sin --activar ni --apagar: %d", code)
	}
	want := []string{
		"GET /api/v1/orgs/acme/access-review?days=30",
		`POST /api/v1/orgs/acme/access-review {"confirm":false,"days":0,"keys":["cuenta:x"]}`,
		`PUT /api/v1/orgs/acme/access-review/reminder {"remind":false}`,
	}
	if strings.Join(pedidas, "|") != strings.Join(want, "|") {
		t.Errorf("pidió %v", pedidas)
	}
}
