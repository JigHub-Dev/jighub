package terminal

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

func TestCamposRecortaElJSON(t *testing.T) {
	respuestas := map[string]string{
		"/api/v1/lista": `{"data":[{"number":1,"title":"uno","author":{"name":"ana","id":"x"},"labels":[{"name":"fallo","color":"rojo"}]},` +
			`{"number":9007199254740993,"title":"dos","author":null,"labels":[]}],"next_cursor":"c2","truncated":false,"total":{"tokens":7,"cost":1}}`,
		"/api/v1/vacia":  `{"data":[],"next_cursor":null}`,
		"/api/v1/objeto": `{"number":1,"title":"uno","body":"largo"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if x, ok := respuestas[r.URL.Path]; ok {
			_, _ = io.WriteString(w, x)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	junto := func(s string) string {
		var b bytes.Buffer
		if err := json.Compact(&b, []byte(s)); err != nil {
			t.Fatalf("no es JSON: %v: %q", err, s)
		}
		return b.String()
	}

	for _, c := range []struct{ ruta, campos, quiero string }{
		{"/lista", "number,author.name,labels.name", `{"data":[{"author":{"name":"ana"},"labels":[{"name":"fallo"}],"number":1},{"author":null,"labels":[],"number":9007199254740993}],"next_cursor":"c2","truncated":false}`},
		{"/lista", "author,author.name", `{"data":[{"author":{"id":"x","name":"ana"}},{"author":null}],"next_cursor":"c2","truncated":false}`},
		{"/lista", "title,total.tokens", `{"data":[{"title":"uno"},{"title":"dos"}],"next_cursor":"c2","total":{"tokens":7},"truncated":false}`},
		{"/vacia", "number,author.name", `{"data":[],"next_cursor":null}`},
		{"/objeto", "title, number", `{"number":1,"title":"uno"}`},
	} {
		code, out, errs := correr(dir, "api", c.ruta, "--campos", c.campos)
		if code != salidaBien || junto(out) != c.quiero {
			t.Errorf("%s %s: %d %s %s", c.ruta, c.campos, code, out, errs)
		}
	}

	for _, c := range []struct {
		ruta, campos string
		dice         []string
	}{
		{"/lista", "numero", []string{"«numero»", "author, labels, number, title"}},
		{"/lista", "author.nombre", []string{"«author.nombre»", "author.id, author.name"}},
		{"/lista", "title.largo", []string{"«title» no tiene campos dentro"}},
		{"/objeto", "titulo", []string{"«titulo»", "body, number, title"}},
		{"/objeto", "title,,number", []string{"separados por comas"}},
	} {
		code, out, errs := correr(dir, "api", c.ruta, "--campos="+c.campos)
		if code != salidaUso || out != "" {
			t.Errorf("%s %s: %d %q %s", c.ruta, c.campos, code, out, errs)
		}
		for _, d := range c.dice {
			if !strings.Contains(errs, d) {
				t.Errorf("%s %s: falta %q en %q", c.ruta, c.campos, d, errs)
			}
		}
		if strings.Contains(errs, "ana") || strings.Contains(errs, "largo\"") {
			t.Errorf("%s %s: salen valores: %q", c.ruta, c.campos, errs)
		}
	}

	// El error del servidor no se recorta.
	code, _, errs := correr(dir, "api", "/nada", "--campos", "number")
	if code != salidaNoExiste || junto(errs) != `{"error":{"code":"not_found","message":"No existe."}}` {
		t.Errorf("error del servidor: %d %s", code, errs)
	}
}

func TestCamposEnLaAyuda(t *testing.T) {
	code, out, errs := correr(t.TempDir(), "ayuda", "--campos", "commands.name")
	var x struct {
		Program  string              `json:"program"`
		Commands []map[string]string `json:"commands"`
	}
	if code != salidaBien || json.Unmarshal([]byte(out), &x) != nil || x.Program != "" || len(x.Commands) != len(ordenes()) {
		t.Fatal(code, errs, out)
	}
	for _, c := range x.Commands {
		if len(c) != 1 || c["name"] == "" {
			t.Fatalf("sobra o falta: %v", c)
		}
	}
	if code, _, _ := correr(t.TempDir(), "guia", "--campos", "name"); code != salidaUso {
		t.Errorf("una orden sin JSON no lo admite: %d", code)
	}
	if _, out, _ := correr(t.TempDir(), "ayuda"); !strings.Contains(out, "--campos") {
		t.Errorf("%s ayuda no dice --campos", terminalid.Nombre)
	}
}
