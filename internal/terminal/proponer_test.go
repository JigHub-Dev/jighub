package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// proponer corre `jh proponer` en la carpeta de un derivado privado y devuelve la salida, los errores y lo enviado.
func proponer(t *testing.T, terminal bool, entrada string, args ...string) (int, string, []byte) {
	t.Helper()
	var subido []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			if r.URL.Path != "/api/v1/proposal-sources" || r.URL.Query().Get("jig_project") != "demo-ana" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"sources":[{"source":"ana/demo","destination":"equipo/demo","jig_project":"demo-ana","from":12,"to":20,"confirm_private":true}]}`)
			return
		}
		if r.URL.Path != "/api/v1/projects/equipo/demo/proposals" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		subido, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":7,"version":1,"url":"https://ejemplo/7"}`)
	}))
	t.Cleanup(srv.Close)
	cfg := conSesion(t, srv.URL)
	c := carpetaFalsa{dir: t.TempDir(), proyecto: "demo-ana", tronco: "principal", archivos: `{"path":"a.txt","op":"modify"}`}
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: append([]string{"proponer"}, args...), Entrada: strings.NewReader(entrada), EntradaEsTerminal: terminal,
		Salida: &out, Errores: &errb, Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba", Jig: c.jig})
	return code, out.String() + errb.String(), subido
}

func TestProponerDesdeUnDerivadoDeduceYPideSoloTituloYTexto(t *testing.T) {
	code, dicho, subido := proponer(t, true, "Arregla el inicio\nNo cargaba\ns\n")
	if code != salidaBien {
		t.Fatalf("salida %d: %s", code, dicho)
	}
	for _, want := range []string{`"title":"Arregla el inicio"`, `"body":"No cargaba"`, `"project":"ana/demo"`, `"from":12`, `"to":20`, `"confirm_private":true`} {
		if !strings.Contains(string(subido), want) {
			t.Errorf("falta %s en lo enviado: %s", want, subido)
		}
	}
	for _, want := range []string{"ana/demo", "equipo/demo", "sin entrar", "#7"} {
		if !strings.Contains(dicho, want) {
			t.Errorf("no dijo %q: %s", want, dicho)
		}
	}
}

func TestProponerUnDerivadoPrivadoSinConfirmarNoEnvia(t *testing.T) {
	for name, c := range map[string]struct {
		terminal bool
		entrada  string
		args     []string
	}{
		"sin terminal y sin bandera": {false, "", []string{"--titulo", "T"}},
		"contesta que no":            {true, "n\n", []string{"--titulo", "T", "--texto", "x"}},
		"sin terminal y sin título":  {false, "", []string{"--publicar-privado"}},
	} {
		code, dicho, subido := proponer(t, c.terminal, c.entrada, c.args...)
		if code != salidaUso || subido != nil {
			t.Errorf("%s: %d %s %s", name, code, dicho, subido)
		}
	}
	code, dicho, subido := proponer(t, false, "", "--titulo", "T", "--publicar-privado", "--permitir-secretos", "a.txt,b.txt")
	if code != salidaBien || !strings.Contains(string(subido), `"allow_secrets":["a.txt","b.txt"]`) {
		t.Errorf("claves confirmadas: %d %s %s", code, dicho, subido)
	}
	if code, dicho, subido := proponer(t, false, "", "--titulo", "T", "--publicar-privado", "--hasta", "@15"); code != salidaBien || !strings.Contains(string(subido), `"to":15`) {
		t.Errorf("con la bandera: %d %s %s", code, dicho, subido)
	}
}
