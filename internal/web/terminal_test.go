package web_test

// El programa de terminal (internal/terminal) contra las rutas de verdad, en modo nube y con la RLS: entrar con código,
// permisos marcados, proyectos elegidos, refresco, revocar desde la web y salir (docs/diseno/TERMINAL.md).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/terminal"
	"jighub/internal/terminalid"
)

// aCasa entrega al manejador lo que el programa mandaría por la red.
type aCasa struct{ h http.Handler }

func (a aCasa) RoundTrip(r *http.Request) (*http.Response, error) {
	in := r.Clone(r.Context())
	in.RemoteAddr, in.RequestURI = "203.0.113.20:40000", in.URL.RequestURI()
	if in.Body == nil {
		in.Body = http.NoBody
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, in)
	res := w.Result()
	res.Request = r
	return res, nil
}

func TestProgramaDeTerminal(t *testing.T) {
	e := newDeviceEnv(t)
	dir := filepath.Join(t.TempDir(), "cfg")
	code := regexp.MustCompile(`[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}`)
	approve := func(user string) {
		b := expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "Conectar el programa de terminal", "no es la tuya", "portátil de ana")
		for perm, marked := range map[string]bool{"project.comment": true, "project.propose": true, "project.land": false, "project.approve": false} {
			if regexp.MustCompile(`value="`+regexp.QuoteMeta(perm)+`"\s+checked`).MatchString(b) != marked {
				t.Errorf("%s debe salir marcado: %v", perm, marked)
			}
		}
		if strings.Contains(b, "acme/secreto") {
			t.Error("ana no ve acme: no se le puede ofrecer")
		}
		form := url.Values{"user_code": {user}, "permiso": {"project.comment", "project.propose"}, "alcance": {"algunos"}, "proyecto": {e.jig.ID.String()}}
		// No actúa como un agente, aunque se cuele el campo.
		asAgent := url.Values{"como": {uuid.NewString()}}
		for k, v := range form {
			asAgent[k] = v
		}
		expect(t, e.cpost(t, "/dispositivo/aprobar", asAgent), 400, "entra como tú")
		expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Terminal conectada")
	}
	run := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		approved := false
		got := terminal.Ejecutar(context.Background(), terminal.Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &out, Errores: &errs,
			Var: func(k string) string {
				if k == strings.ToUpper(terminalid.Nombre)+"_CONFIG" {
					return dir
				}
				return ""
			},
			Maquina: "portátil de ana", Sistema: "darwin arm64", Transporte: aCasa{e.h},
			Dormir: func(context.Context, time.Duration) error {
				if approved {
					t.Fatal("siguió esperando después de aprobar")
				}
				approved = true
				approve(code.FindString(out.String()))
				return nil
			}})
		all := out.String() + errs.String()
		for _, prefix := range []string{"jh_oat_", "jh_ort_", "jh_dvc_"} {
			if strings.Contains(all, prefix) {
				t.Errorf("%v: se imprimió un secreto %s", args, prefix)
			}
		}
		return got, all
	}
	must := func(want int, contains string, args ...string) {
		t.Helper()
		if got, out := run(args...); got != want || !strings.Contains(out, contains) {
			t.Errorf("%v: salida %d (se esperaba %d) %s", args, got, want, out)
		}
	}

	must(0, "como @ana", "entrar", origin)
	scopes := func() []string {
		var s []string
		if err := e.pl.QueryRow(context.Background(), `SELECT scopes FROM oauth_grants WHERE jkt <> '' AND revoked_at IS NULL`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		slices.Sort(s)
		return s
	}
	if got := scopes(); !slices.Equal(got, []string{"project.comment", "project.propose", "project.read", "user.read"}) {
		t.Fatalf("permisos de la sesión: %v", got)
	}
	must(0, "@ana (person)", "quien")
	must(0, "Abierto el issue #1", "issue", "abrir", "equipo/jig", "--titulo", "Falla al entrar", "--texto", "al escribir el código")
	must(0, "Falla al entrar", "issues", "equipo/jig")
	must(0, "Comentario publicado", "issue", "comentar", "equipo/jig", "1", "--texto", "visto en la terminal")
	must(0, "visto en la terminal", "issue", "ver", "equipo/jig", "1")
	must(0, "", "avisos")
	must(0, "", "propuestas", "equipo/jig")
	must(5, "not_found", "issues", "acme/secreto")
	// Sin «Entrar al tronco» no publica nada.
	must(4, "forbidden", "version", "crear", "equipo/jig", "v1.0.0")

	b := expect(t, e.get(t, "/ajustes/maquinas"), 200, "Sesiones de jig y de la terminal", "Programa de terminal", "portátil de ana", "comentar")
	if strings.Contains(b, "Ninguna. Se crean") {
		t.Error("la sesión de la terminal no sale en la lista")
	}

	// Vencido el de acceso, refresca solo y guarda el par nuevo.
	archivos, _ := filepath.Glob(filepath.Join(dir, "servidores", "*", "sesion.json"))
	if len(archivos) != 1 {
		t.Fatalf("la sesión se guarda en la carpeta de su servidor: %v", archivos)
	}
	file := archivos[0]
	read := func() map[string]any {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	old := read()
	old["vence"] = "2000-01-01T00:00:00Z"
	raw, _ := json.Marshal(old)
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	must(0, "@ana", "quien")
	if s := read(); s["token"] == old["token"] || s["refresco"] == old["refresco"] {
		t.Error("no rotó")
	}

	// Revocar en la web corta al momento, también el token de acceso.
	var id uuid.UUID
	if err := e.pl.QueryRow(context.Background(), `SELECT id FROM oauth_grants WHERE jkt <> '' AND revoked_at IS NULL`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/ajustes/maquinas/sesiones/"+id.String()+"/revocar", url.Values{})
	must(3, "Vuelve a entrar", "quien")

	must(0, "como @ana", "entrar", origin)
	must(0, "Sesión cerrada", "salir")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("salir no borró la sesión: %v", err)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM oauth_grants WHERE jkt <> '' AND revoked_at IS NULL`); n != 0 {
		t.Errorf("salir no la cerró en el servidor: %d", n)
	}

	// El cliente de la terminal no pide tokens para jigd.
	m := nuevaMaquina(t, "203.0.113.21")
	got, out := e.oauth(t, "/oauth/device_authorization", m.ip, m.proof("POST", origin+"/oauth/device_authorization"),
		url.Values{"client_id": {terminalid.ClientID}, "resource": {"jigd"}})
	want(t, got, out, 400, "invalid_target")
}
