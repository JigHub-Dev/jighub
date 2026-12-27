package api_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/terminal"
)

// Con las pruebas en rojo y ningún verde anterior, la API da el motivo en el idioma que se le pide y jh lo enseña donde dice
// cómo va la verificación. Sin `blocked`, que es como contesta un jig anterior, no cambia nada.
func TestSinVerdeNuncaEnLaAPIYEnJh(t *testing.T) {
	const (
		es = "Las pruebas fallan y todavía no hay ningún punto bueno"
		en = "The tests fail and there is no good point yet"
	)
	for _, c := range []struct {
		name string
		why  string
	}{
		{"nunca hubo verde", "nunca hubo un @verde y no hay ningún cambio anterior con orden de prueba: no se puede saber"},
		{"un jig que no manda blocked", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setup(t)
			f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
				switch op {
				case "folders":
					return map[string]any{"tip": 3, "folders": []any{}, "trunk": map[string]any{"tip": 3, "green": nil, "incident": nil, "unfull": 3, "unverified": 3}}, ""
				case "verify_status":
					v := map[string]any{"enabled": true, "mode": "continuous", "tip": 3, "green": nil, "incident": nil, "reverts": []any{}, "unverified": 3}
					if c.why != "" {
						v["blocked"] = map[string]any{"tip": 3, "why": c.why}
					}
					return v, ""
				}
				return nil, "InvalidArgument"
			})
			f.seedTrunk(t, f.priv, 3)
			token := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
			srv := f.servidor(t)
			want := c.why != ""
			for _, path := range []string{"/trunk", "/verification", "/verification/why"} {
				for lang, text := range map[string]string{"": es, "en": en} {
					req := httptest.NewRequest("GET", "/api/v1/projects/acme/cerrado"+path, nil)
					req.RemoteAddr = "198.51.100.3:5555"
					req.Header.Set("Authorization", "Bearer "+token)
					if lang != "" {
						req.Header.Set("Accept-Language", lang)
					}
					w := httptest.NewRecorder()
					f.serve(w, req)
					if w.Code != 200 || strings.Contains(w.Body.String(), text) != want || strings.Contains(w.Body.String(), "no_green_yet") != want {
						t.Errorf("%s %q: %d %s", path, lang, w.Code, w.Body.String())
					}
				}
			}
			for lang, text := range map[string]string{"es_ES.UTF-8": es, "en_US.UTF-8": en} {
				dir := filepath.Join(t.TempDir(), "cfg")
				jh := func(stdin string, args ...string) (int, string) {
					var out bytes.Buffer
					code := terminal.Ejecutar(context.Background(), terminal.Entorno{Args: args, Entrada: strings.NewReader(stdin), Salida: &out, Errores: &out,
						Var: func(k string) string {
							switch k {
							case "JH_CONFIG":
								return dir
							case "LANG":
								return lang
							}
							return ""
						}, Maquina: "prueba", Sistema: "prueba"})
					return code, out.String()
				}
				if code, out := jh(token+"\n", "entrar", srv, "--con-token"); code != 0 {
					t.Fatalf("jh entrar: %d %s", code, out)
				}
				for _, args := range [][]string{{"tronco"}, {"verificacion"}, {"verificacion", "por-que"}, {"proyecto", "ver"}} {
					code, out := jh("", append(args, "acme/cerrado")...)
					if code != 0 || strings.Contains(out, text) != want {
						t.Errorf("jh %v (%s): %d %s", args, lang, code, out)
					}
				}
			}
		})
	}
}
