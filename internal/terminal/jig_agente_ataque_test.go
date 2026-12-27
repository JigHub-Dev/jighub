package terminal

// Ataques a «jh jig»: el token largo no llega a jig ni a su jigd, lo que queda en disco es solo de su dueño, nada va a la carpeta
// de jig de la persona y, con la puerta cerrada o el canje negado, jig no se arranca.

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type agenteDePrueba struct {
	t        *testing.T
	url      string
	casa     string
	visto    string // lo que deja el jig de prueba
	pedidos  []string
	agente   bool   // jig_agent
	rechaza  string // error de OAuth del canje
	proyecto bool   // existe
	publico  bool
	orden    string // la de jig; vacía, «log»
	dormir   func(context.Context, time.Duration) error
}

func nuevoAgenteDePrueba(t *testing.T) *agenteDePrueba {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("el jig de prueba es un guion de sh")
	}
	a := &agenteDePrueba{t: t, casa: t.TempDir(), visto: t.TempDir(), agente: true, proyecto: true}
	bin := t.TempDir()
	guion := "#!/bin/sh\nenv > \"$VISTO/entorno\"\nprintf '%s\\n' \"$@\" > \"$VISTO/orden\"\n"
	if err := os.WriteFile(filepath.Join(bin, "jig"), []byte(guion), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("VISTO", a.visto)
	srv := httptest.NewServer(http.HandlerFunc(a.sirve))
	t.Cleanup(srv.Close)
	a.url = srv.URL
	return a
}

func (a *agenteDePrueba) sirve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	a.pedidos = append(a.pedidos, r.Method+" "+r.URL.Path)
	switch {
	case r.URL.Path == "/oauth/token" && a.rechaza != "":
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"`+a.rechaza+`","error_description":"no"}`)
	case r.URL.Path == "/oauth/token":
		_, _ = io.WriteString(w, `{"access_token":"token-corto-de-jigd","token_type":"DPoP","expires_in":300}`)
	case r.URL.Path == "/api/v1/user/upload" && a.agente:
		_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com","jig_agent":true}`)
	case r.URL.Path == "/api/v1/user/upload":
		_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com"}`)
	case r.URL.Path == "/api/v1/projects/acme/tienda" && a.proyecto:
		vis := "private"
		if a.publico {
			vis = "public"
		}
		_, _ = io.WriteString(w, `{"org":"acme","slug":"tienda","jig_project":"tienda","visibility":"`+vis+`"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
	}
}

func (a *agenteDePrueba) corre(token string, mas map[string]string) (int, string) {
	a.t.Helper()
	entorno := map[string]string{variableToken: token, variableServidor: a.url, "HOME": a.casa, variableConfig: filepath.Join(a.casa, "cfg")}
	for k, v := range mas {
		entorno[k] = v
	}
	// Como de verdad: el token también está en el entorno del proceso, que es el que hereda jig.
	a.t.Setenv(variableToken, token)
	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"jig", "acme/tienda", "--", cmp.Or(a.orden, "log")}, Entrada: strings.NewReader(""),
		Salida: &salida, Errores: &errores, Var: func(k string) string { return entorno[k] }, Dormir: a.dormir})
	todo := salida.String() + errores.String()
	if strings.Contains(todo, token) || strings.Contains(todo, "token-corto-de-jigd") {
		a.t.Fatalf("se imprimió un token: %s", todo)
	}
	return code, todo
}

func (a *agenteDePrueba) arrancoJig() bool {
	_, err := os.Stat(filepath.Join(a.visto, "entorno"))
	return err == nil
}

func (a *agenteDePrueba) canjeo() bool { return slices.Contains(a.pedidos, "POST /oauth/token") }

func TestJhJigNoDejaElTokenLargoAlAlcanceDeJig(t *testing.T) {
	a := nuevoAgenteDePrueba(t)
	code, todo := a.corre(tokenAgente, nil)
	if code != salidaBien {
		t.Fatalf("%d %s", code, todo)
	}
	entorno, err := os.ReadFile(filepath.Join(a.visto, "entorno"))
	if err != nil {
		t.Fatal(err)
	}
	hogar := filepath.Join(a.casa, ".jh-jig", "acme", "tienda")
	contiene(t, string(entorno), "JIG_HOME="+hogar+"\n", "JIG_TOKEN_FILE="+filepath.Join(hogar, "token")+"\n", "JIG_REMOTE=https://jig.example.com\n")
	if strings.Contains(string(entorno), tokenAgente) || strings.Contains(string(entorno), variableToken+"=") {
		t.Error("jig heredó el token largo")
	}
	for _, f := range []string{filepath.Join(hogar, "token"), filepath.Join(hogar, "remotes", "jig.example.com", "dpop.key")} {
		if info, err := os.Stat(f); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, err, info)
		}
	}
	if err := filepath.WalkDir(a.casa, func(ruta string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if raw, err := os.ReadFile(ruta); err != nil || bytes.Contains(raw, []byte(tokenAgente)) {
			t.Errorf("el token largo quedó en %s (%v)", ruta, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.casa, ".jig")); !os.IsNotExist(err) {
		t.Error("tocó el jig de la persona")
	}
}

func TestJhJigDiceComoSeguirSinJigLogin(t *testing.T) {
	a := nuevoAgenteDePrueba(t)
	a.orden = "clone"
	if code, todo := a.corre(tokenAgente, nil); code != salidaBien || !strings.Contains(todo, `jig acme/tienda -- start "tarea"`) {
		t.Fatalf("%d %s", code, todo)
	}
}

func TestJhJigNoEscribeEnElJigDeLaPersona(t *testing.T) {
	a := nuevoAgenteDePrueba(t)
	suya := filepath.Join(a.casa, ".jig")
	if err := os.MkdirAll(filepath.Join(suya, "dentro"), 0o700); err != nil {
		t.Fatal(err)
	}
	enlace := filepath.Join(a.casa, "atajo")
	if err := os.Symlink(filepath.Join(suya, "dentro"), enlace); err != nil {
		t.Fatal(err)
	}
	directo := filepath.Join(a.casa, "otra")
	if err := os.MkdirAll(filepath.Join(directo, "acme"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(suya, filepath.Join(directo, "acme", "tienda")); err != nil {
		t.Fatal(err)
	}
	for _, carpeta := range []string{suya, filepath.Join(suya, "x"), enlace, filepath.Join(enlace, "nueva"), directo, filepath.Join(a.casa, ".JIG")} {
		if _, err := os.Stat(carpeta); strings.HasSuffix(carpeta, ".JIG") && err != nil {
			continue // donde las mayúsculas cuentan es otra carpeta
		}
		a.pedidos = nil
		code, todo := a.corre(tokenAgente, map[string]string{variableCarpetaJig: carpeta})
		if code != salidaUso || a.canjeo() || a.arrancoJig() {
			t.Errorf("%s: %d %s %q", carpeta, code, todo, a.pedidos)
		}
	}
	for _, f := range []string{filepath.Join(suya, "token"), filepath.Join(suya, "dentro", "acme")} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("se escribió %s", f)
		}
	}
}

func TestJhJigCerradoONegadoNoArrancaJig(t *testing.T) {
	casos := []struct {
		nombre  string
		token   string
		prepara func(a *agenteDePrueba)
		quiere  int
		canjea  bool
	}{
		{"jigd que no corta", tokenAgente, func(a *agenteDePrueba) { a.agente = false }, salidaServidor, false},
		{"token de persona", "jh_pat_" + strings.TrimPrefix(tokenAgente, "jh_agt_"), func(*agenteDePrueba) {}, salidaSesion, false},
		{"proyecto que no ve", tokenAgente, func(a *agenteDePrueba) { a.proyecto = false }, salidaNoExiste, false},
		{"revocado o en pausa", tokenAgente, func(a *agenteDePrueba) { a.rechaza = "invalid_grant" }, salidaSesion, true},
		{"sin permiso", tokenAgente, func(a *agenteDePrueba) { a.rechaza = "invalid_scope" }, salidaPermiso, true},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			a := nuevoAgenteDePrueba(t)
			c.prepara(a)
			code, todo := a.corre(c.token, nil)
			if code != c.quiere || a.canjeo() != c.canjea || a.arrancoJig() {
				t.Fatalf("%d %s %q", code, todo, a.pedidos)
			}
			if _, err := os.Stat(filepath.Join(a.casa, ".jh-jig", "acme", "tienda", "token")); !os.IsNotExist(err) {
				t.Error("quedó un token en disco")
			}
		})
	}
}

// Quien contribuye sin rol en un proyecto público: el token no lleva alcance de él, así que jig va sin sesión y se dice cómo
// proponer. Entrar cambios no se intenta.
func TestJhJigSinRolEnUnPublicoLeeYDiceComoProponer(t *testing.T) {
	a := nuevoAgenteDePrueba(t)
	a.publico, a.rechaza, a.orden = true, "invalid_scope", "clone"
	code, todo := a.corre(tokenAgente, nil)
	if code != salidaBien || !a.arrancoJig() || !strings.Contains(todo, "propuesta abrir acme/tienda --titulo T --carpeta .") || strings.Contains(todo, `land "por qué"`) {
		t.Fatalf("%d %s %q", code, todo, a.pedidos)
	}
	entorno, err := os.ReadFile(filepath.Join(a.visto, "entorno"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(entorno), "JIG_TOKEN_FILE=/") {
		t.Error("jig recibió un token")
	}
	a = nuevoAgenteDePrueba(t)
	a.publico, a.rechaza, a.orden = true, "invalid_scope", "land"
	if code, todo = a.corre(tokenAgente, nil); code != salidaPermiso || a.arrancoJig() || !strings.Contains(todo, "propuesta abrir acme/tienda") {
		t.Fatalf("land: %d %s", code, todo)
	}
}

// Las carpetas que da «jh jig» no cuelgan de ~/.jig: para preguntarles hay que decirle a jig su hogar, y solo el de lo que escribe
// jh, nunca el que diga la carpeta.
func TestHogarDeLaCarpetaDeUnAgente(t *testing.T) {
	casa, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	suya := filepath.Join(casa, ".jh-jig", "acme", "tienda", "remotes", "s", "work", "tienda-01")
	otra := filepath.Join(casa, "proyecto")
	for _, d := range []string{suya, otra} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	entorno := map[string]string{"HOME": casa}
	variable := func(k string) string { return entorno[k] }
	if h := hogarDeLaCarpeta(variable, suya); h != filepath.Join(casa, ".jh-jig", "acme", "tienda") {
		t.Errorf("hogar %q", h)
	}
	if h := hogarDeLaCarpeta(variable, otra); h != "" {
		t.Errorf("fuera de lo de jh: %q", h)
	}
	entorno["JIG_HOME"] = otra
	if h := hogarDeLaCarpeta(variable, suya); h != "" {
		t.Errorf("con JIG_HOME puesto: %q", h)
	}
}
