package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAbrirUnIssueConFormularioDesdeLaTerminal(t *testing.T) {
	var cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/issue-templates") {
			_, _ = io.WriteString(w, `{"blank_enabled":false,"templates":[{"template":"fallo","name":"Fallo","about":"Algo no va","labels":[],"title_prefix":"[fallo] ",
"fields":[{"id":"que-paso","type":"textarea","label":"Qué pasó","required":true},{"id":"gravedad","type":"dropdown","label":"Gravedad","options":["Poca","Mucha"]},
{"id":"donde","type":"checkboxes","label":"Dónde","options":["Web","API"]}]}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		cuerpo = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":4,"url":"u"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "issue", "plantillas", "o/p")
	if code != 0 || !strings.Contains(out, "solo admite issues con plantilla") || !strings.Contains(out, "que-paso*, gravedad, donde") {
		t.Fatalf("lista: %d %s %s", code, out, errs)
	}
	code, out, errs = correr(dir, "issue", "plantillas", "o/p", "--plantilla", "fallo")
	for _, quiero := range []string{"que-paso (texto largo, obligatorio): Qué pasó", "Opciones: Poca | Mucha", "--campo que-paso=…", "«[fallo] »"} {
		if code != 0 || !strings.Contains(out, quiero) {
			t.Errorf("detalle sin %q: %d %s %s", quiero, code, out, errs)
		}
	}
	if code, _, errs = correr(dir, "issue", "plantillas", "o/p", "--plantilla", "nada"); code != salidaNoExiste || !strings.Contains(errs, "Tiene: fallo") {
		t.Errorf("plantilla que no está: %d %s", code, errs)
	}

	largo := filepath.Join(t.TempDir(), "paso.md")
	if err := os.WriteFile(largo, []byte("se rompe"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs = correr(dir, "issue", "abrir", "o/p", "--titulo", "T", "--plantilla", "fallo",
		"--campo-de", "que-paso="+largo, "--campo", "gravedad=Mucha", "--campo", "donde=Web", "--campo", "donde=API")
	if code != 0 {
		t.Fatalf("abrir: %d %s %s", code, out, errs)
	}
	for _, quiero := range []string{`"que-paso":"se rompe"`, `"gravedad":"Mucha"`, `"donde":["Web","API"]`, `"template":"fallo"`} {
		if !strings.Contains(cuerpo, quiero) {
			t.Errorf("el cuerpo no lleva %s: %s", quiero, cuerpo)
		}
	}
	if code, _, _ = correr(dir, "issue", "abrir", "o/p", "--titulo", "T", "--campo", "a=b"); code != salidaUso {
		t.Errorf("--campo sin --plantilla: %d", code)
	}
	if code, _, _ = correr(dir, "issue", "abrir", "o/p", "--titulo", "T", "--plantilla", "fallo", "--campo", "suelto"); code != salidaUso {
		t.Errorf("--campo sin id=valor: %d", code)
	}
	if code, _, _ = correr(dir, "issue", "abrir", "o/p", "--titulo", "T", "--titulo", "U"); code != salidaUso {
		t.Errorf("lo demás sigue yendo una vez: %d", code)
	}
}

func TestElTextoDeUnaPlantillaDePropuesta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"templates":[{"template":"predeterminada","name":"La del proyecto","body":"## Por qué"},{"template":"arreglo","name":"Arreglo","body":"## Qué rompía"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		args   []string
		quiero string
	}{
		{[]string{"propuesta", "plantilla", "o/p"}, "## Por qué"},
		{[]string{"propuesta", "plantilla", "o/p", "--plantilla", "arreglo"}, "## Qué rompía"},
		{[]string{"propuesta", "plantilla", "o/p", "--plantilla", "nada"}, "No tiene la plantilla «nada»"},
	} {
		if code, out, errs := correr(dir, c.args...); code != 0 || !strings.Contains(out, c.quiero) {
			t.Errorf("%v: %d %s %s", c.args, code, out, errs)
		}
	}
}
