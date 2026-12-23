package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «issue lote» traduce la acción en español a la de la API y dice qué pasó con cada uno.
func TestIssueLote(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		_, _ = io.WriteString(w, `{"done":[1],"skipped":[2],"failed":[{"number":5,"message":"No existe ese issue."}],"project":"q","moved":[{"from":1,"number":8}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const ruta = "POST /api/v1/projects/o/p/issues/bulk "
	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"issue", "lote", "o/p", "1,#2,5", "cerrar"}, `{"action":"close","numbers":[1,2,5],"value":"resolved"}`},
		{[]string{"issue", "lote", "o/p", "1", "descartar"}, `{"action":"close","numbers":[1],"value":"not_planned"}`},
		{[]string{"issue", "lote", "o/p", "1", "etiquetar", "--valor", "fallo"}, `{"action":"label","numbers":[1],"value":"fallo"}`},
		{[]string{"issue", "lote", "o/p", "1", "vence", "--valor", "2030-01-02"}, `{"action":"due_on","numbers":[1],"value":"2030-01-02"}`},
		{[]string{"issue", "lote", "o/p", "1", "mover", "--valor", "q"}, `{"action":"transfer","numbers":[1],"value":"q"}`},
		{[]string{"issue", "lote", "o/p", "1,2", "encolar", "--valor", "alta"}, `{"action":"queue","numbers":[1,2],"value":"alta"}`},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != salidaOtro || visto != ruta+c.pide {
			t.Errorf("%v: %d %q %s", c.args, code, visto, errs)
		}
		for _, want := range []string{"#1 es ahora q#8.", "Ya estaban así: #2.", "Falló #5: No existe ese issue."} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: falta %q en %q", c.args, want, out)
			}
		}
	}
	visto = ""
	for _, mal := range [][]string{
		{"issue", "lote", "o/p", "x", "cerrar"},
		{"issue", "lote", "o/p", "1", "borrar"},
	} {
		if code, _, _ := correr(dir, mal...); code != salidaUso || visto != "" {
			t.Errorf("%v: %d %q", mal, code, visto)
		}
	}
}

// «--simular» manda dry_run, lo dice y sale con 0 aunque algo fallaría.
func TestIssueLoteSimular(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = strings.TrimSpace(string(b))
		_, _ = io.WriteString(w, `{"dry_run":true,"done":[1],"skipped":[2],"failed":[{"number":5,"message":"No existe ese issue."}],"project":"q","transfers":[{"number":1,"comments":3,"lost_labels":["fallo"]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "issue", "lote", "o/p", "1,2,5", "mover", "--valor", "q", "--simular")
	if code != 0 || visto != `{"action":"transfer","dry_run":true,"numbers":[1,2,5],"value":"q"}` {
		t.Fatalf("%d %q %s", code, visto, errs)
	}
	for _, want := range []string{"Simulacro: no se cambió nada.", "#1 pasaría a q con 3 comentarios. Pierde las etiquetas fallo.", "Ya están así: #2.", "Fallaría #5: No existe ese issue."} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %q", want, out)
		}
	}
}
