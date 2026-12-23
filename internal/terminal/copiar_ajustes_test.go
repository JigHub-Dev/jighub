package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Sin --aplicar se pide un ensayo y se escribe cómo aplicarlo, con las secciones que se encenderían.
func TestAjustesCopiarEnsayaPorOmision(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"applied":false,"notes":[],"results":[{"project":"web","changes":["Sección Wiki: se enciende"],"sections_turned_on":["wiki"]}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "ajustes", "copiar", "o", "base", "web", "--que", "secciones")
	if code != salidaBien || vista != "POST /api/v1/orgs/o/settings-copy" || !strings.Contains(cuerpo, `"dry_run":true`) ||
		!strings.Contains(out, "jh ajustes copiar o base web --que secciones --encender web:wiki --aplicar") {
		t.Errorf("ensayo: %d %q %q %q %s", code, vista, cuerpo, out, errs)
	}
	if code, _, _ := correr(dir, "ajustes", "copiar", "o", "base", "web", "--que", "secciones", "--encender", "web:wiki", "--aplicar"); code != salidaBien ||
		!strings.Contains(cuerpo, `"dry_run":false`) || !strings.Contains(cuerpo, `"sections_to_turn_on":{"web":["wiki"]}`) {
		t.Errorf("aplicar: %d %q", code, cuerpo)
	}
	vista = ""
	if code, _, _ := correr(dir, "ajustes", "copiar", "o", "base", "web", "--que", "reglas", "--aplicar"); code != salidaUso || vista != "" {
		t.Errorf("reglas: %d %q", code, vista)
	}
}

// Los ajustes nuevos se piden con sus nombres en español y la salida cuenta por parte.
func TestAjustesCopiarCuentaPorParte(t *testing.T) {
	var cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		cuerpo = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"applied":true,"notes":[],"results":[{"project":"web","changes":["Hito «v1»: nuevo"],"parts":[{"setting":"milestones","copied":1,"skipped":2,"failed":0}]}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "ajustes", "copiar", "o", "base", "web", "--que", "categorias,hitos,revision,automatizaciones", "--aplicar")
	if code != salidaBien || !strings.Contains(cuerpo, `"settings":["categories","milestones","reviews","automations"]`) ||
		!strings.Contains(out, "por parte: hitos: copiados 1, dejados 2, fallidos 0") {
		t.Errorf("por parte: %d %q %q %s", code, cuerpo, out, errs)
	}
}
