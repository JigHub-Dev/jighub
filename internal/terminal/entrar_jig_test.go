package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Al entrar, si jig no tiene sesión en el servidor que recibe los repositorios, se dice en una línea la orden exacta; con
// sesión, o si jig falla por otra cosa, no se dice nada. La credencial de jh no sale nunca.
func TestEntrarDiceComoEntrarConJig(t *testing.T) {
	const remoto = "https://jig.ejemplo.test"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/user/upload" {
			_ = json.NewEncoder(w).Encode(map[string]any{"jig_remote": remoto})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"handle": "ana", "kind": "person"})
	}))
	defer srv.Close()
	for nombre, c := range map[string]struct {
		jig   string
		avisa bool
	}{
		"sin sesión":                  {`{"ok":false,"error":{"message":"esta máquina no ha entrado en ` + remoto + `: jig login ` + remoto + `"}}`, true},
		"con sesión":                  {`{"ok":true,"result":{"records":[]}}`, false},
		"otro fallo":                  {`{"ok":false,"error":{"message":"no se pudo conectar"}}`, false},
		"sin el proyecto de la sonda": {`{"ok":false,"error":{"message":"no existe el proyecto jh-sesion en jig.ejemplo.test o tu cuenta no tiene acceso; si es nuevo, créalo antes en la web"}}`, false},
	} {
		var out, errb bytes.Buffer
		cfg := filepath.Join(t.TempDir(), "cfg")
		var pedido []string
		code := Ejecutar(context.Background(), Entorno{Args: []string{"entrar", srv.URL, "--con-token"}, Entrada: strings.NewReader(tokenAgente + "\n"),
			Salida: &out, Errores: &errb, Maquina: "prueba", Sistema: "prueba",
			Var: func(k string) string {
				if k == variableConfig {
					return cfg
				}
				return ""
			},
			Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
				pedido = a
				return []byte(c.jig), nil
			}})
		if code != 0 {
			t.Fatalf("%s: %d %s %s", nombre, code, out.String(), errb.String())
		}
		var lineas []string
		for _, l := range strings.Split(out.String(), "\n") {
			if strings.Contains(l, "login "+remoto) {
				lineas = append(lineas, l)
			}
		}
		if c.avisa && len(lineas) != 1 || !c.avisa && len(lineas) != 0 {
			t.Errorf("%s: líneas con la orden: %q", nombre, lineas)
		}
		if strings.Join(pedido, " ") != "--server "+remoto+" --project jh-sesion log -n 1 --json" {
			t.Errorf("%s: a jig se le preguntó %q", nombre, pedido)
		}
		if strings.Contains(out.String()+errb.String(), tokenAgente) {
			t.Errorf("%s: salió la credencial", nombre)
		}
	}
}

// Donde la instalación no recibe repositorios, «subir» dice quién lo abre y cómo meter código mientras.
func TestSubirSinRedDiceQueHacer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"jig_remote": ""})
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "subir", t.TempDir())
	for _, quiere := range []string{"quien la administra", "jh proyecto crear", "jh escribir"} {
		if code == 0 || !strings.Contains(errs, quiere) {
			t.Fatalf("falta %q: %d %s %s", quiere, code, out, errs)
		}
	}
}
