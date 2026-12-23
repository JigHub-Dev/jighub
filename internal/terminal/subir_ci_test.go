package terminal

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ciDePrueba es un jighub que canjea tokens y un jig que mira con qué se le llama.
type ciDePrueba struct {
	t          *testing.T
	repo, url  string
	canjes     []string // el alcance pedido en cada uno
	pedidos    []string
	ordenesJig []string
	carpeta    string // el JIG_HOME que vio jig
	falta      bool   // el proyecto no existe
	rechaza    string // el error de OAuth del canje
}

func nuevoCIDePrueba(t *testing.T) *ciDePrueba {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	c := &ciDePrueba{t: t, repo: filepath.Join(t.TempDir(), "tienda")}
	if err := os.Mkdir(c.repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", c.repo, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(c.repo, "a.txt"), []byte("uno\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-qm", "uno")
	srv := httptest.NewServer(http.HandlerFunc(c.sirve))
	t.Cleanup(srv.Close)
	c.url = srv.URL
	return c
}

func (c *ciDePrueba) sirve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	c.pedidos = append(c.pedidos, r.Method+" "+r.URL.Path)
	if r.URL.Path == "/oauth/token" {
		if r.Header.Get("DPoP") == "" || r.PostFormValue("subject_token") != tokenAgente ||
			r.PostFormValue("grant_type") != "urn:ietf:params:oauth:grant-type:token-exchange" {
			c.t.Errorf("canje mal pedido: %v", r.PostForm)
		}
		c.canjes = append(c.canjes, r.PostFormValue("scope"))
		if c.rechaza != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"`+c.rechaza+`","error_description":"no"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"token-corto-de-jigd","token_type":"DPoP","expires_in":300}`)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+tokenAgente {
		c.t.Errorf("la API sin el token: %s", r.URL.Path)
	}
	switch {
	case r.URL.Path == "/api/v1/user/upload":
		_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com"}`)
	case r.URL.Path == "/api/v1/projects/acme/tienda" && !c.falta:
		_, _ = io.WriteString(w, `{"org":"acme","slug":"tienda","jig_project":"tienda","visibility":"private"}`)
	case r.URL.Path == "/api/v1/projects/acme/tienda/tree":
		_, _ = io.WriteString(w, `{"tx":1,"entries":[]}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe."}}`)
	}
}

func (c *ciDePrueba) jig(_ context.Context, _ string, a ...string) ([]byte, error) {
	c.ordenesJig = append(c.ordenesJig, strings.Join(a, " "))
	c.carpeta = os.Getenv("JIG_HOME")
	if os.Getenv(variableToken) != "" {
		c.t.Error("jig heredó el token largo")
	}
	token, err := os.ReadFile(os.Getenv("JIG_TOKEN_FILE"))
	if err != nil || string(token) != "token-corto-de-jigd" {
		c.t.Errorf("jig sin su token: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(c.carpeta, "remotes", "jig.example.com", "dpop.key"))
	if err != nil || len(raw) != 83 {
		c.t.Fatalf("jig sin su clave: %v (%d)", err, len(raw))
	}
	clave, err := x509.ParsePKCS8PrivateKey(raw)
	if k, ok := clave.(ed25519.PrivateKey); err != nil || !ok || !bytes.Equal(raw[51:], k.Public().(ed25519.PublicKey)) {
		c.t.Errorf("la clave no es un PKCS#8 con su pública: %v", err)
	}
	if slices.Contains(a, "upload") {
		return []byte(`{"ok":true,"result":{"commits":1,"tx":2}}`), nil
	}
	return []byte(`{"ok":true,"result":[]}`), nil
}

func (c *ciDePrueba) corre(entorno map[string]string, args ...string) (int, string) {
	c.t.Helper()
	cfg := filepath.Join(c.t.TempDir(), "cfg") // sin ninguna sesión guardada
	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores, Jig: c.jig,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return entorno[k]
		}})
	todo := salida.String() + errores.String()
	if strings.Contains(todo, tokenAgente) || strings.Contains(todo, "token-corto-de-jigd") {
		c.t.Fatalf("se imprimió un token: %s", todo)
	}
	if _, err := os.Stat(cfg); err == nil {
		c.t.Error("--ci no guarda nada")
	}
	return code, todo
}

func (c *ciDePrueba) args(mas ...string) []string {
	return append([]string{"subir", c.repo, "--ci", "--dueno", "acme", "--nombre", "tienda"}, mas...)
}

func TestSubirEnCIUsaElTokenDelEntornoSinMostrarlo(t *testing.T) {
	c := nuevoCIDePrueba(t)
	t.Setenv(variableToken, tokenAgente)
	antes := os.Getenv("JIG_HOME")
	code, todo := c.corre(map[string]string{variableToken: tokenAgente, variableServidor: c.url}, c.args()...)
	if code != salidaBien {
		t.Fatalf("%d %s", code, todo)
	}
	contiene(t, todo, "Subido acme/tienda")
	if !slices.Equal(c.canjes, []string{"project:tienda:read project:tienda:land"}) {
		t.Errorf("alcance: %q", c.canjes)
	}
	if !slices.ContainsFunc(c.ordenesJig, func(a string) bool { return strings.Contains(a, "git upload") }) {
		t.Errorf("no subió: %q", c.ordenesJig)
	}
	if _, err := os.Stat(c.carpeta); c.carpeta == "" || !os.IsNotExist(err) {
		t.Errorf("la carpeta del token se quedó: %q", c.carpeta)
	}
	if os.Getenv("JIG_HOME") != antes || os.Getenv(variableToken) != "" {
		t.Error("el entorno no quedó como debía")
	}

	// Mirar solo pide leer, y el token puede venir de un archivo.
	c.canjes = nil
	archivo := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(archivo, []byte(tokenAgente+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, todo := c.corre(map[string]string{variableTokenArchivo: archivo}, c.args("--estado", "--servidor", c.url, "--json")...); code != salidaBien {
		t.Fatalf("%d %s", code, todo)
	} else if !json.Valid([]byte(todo)) {
		t.Errorf("con --json: %s", todo)
	}
	if !slices.Equal(c.canjes, []string{"project:tienda:read"}) {
		t.Errorf("alcance al mirar: %q", c.canjes)
	}
}

func TestSubirEnCIFallaClaroSinPreguntarNiCrear(t *testing.T) {
	c := nuevoCIDePrueba(t)
	bien := map[string]string{variableToken: tokenAgente, variableServidor: c.url}
	casos := []struct {
		nombre  string
		entorno map[string]string
		args    []string
		quiere  int
		dice    string
	}{
		{"sin destino", bien, []string{"subir", c.repo, "--ci"}, salidaUso, "--dueno"},
		{"sin servidor", map[string]string{variableToken: tokenAgente}, c.args(), salidaUso, variableServidor},
		{"sin token", map[string]string{variableServidor: c.url}, c.args(), salidaSesion, variableToken},
		{"dos tokens", map[string]string{variableServidor: c.url, variableToken: tokenAgente, variableTokenArchivo: "x"}, c.args(), salidaUso, "no los dos"},
		{"no es un token", map[string]string{variableServidor: c.url, variableToken: "secreto-de-otra-cosa"}, c.args(), salidaSesion, "no es un token"},
	}
	for _, x := range casos {
		code, todo := c.corre(x.entorno, x.args...)
		if code != x.quiere || !strings.Contains(todo, x.dice) || strings.Contains(todo, "secreto-de-otra-cosa") {
			t.Errorf("%s: %d %s", x.nombre, code, todo)
		}
	}

	c.falta, c.pedidos = true, nil
	if code, todo := c.corre(bien, c.args()...); code != salidaNoExiste || !strings.Contains(todo, "no se crea") {
		t.Errorf("sin proyecto: %d %s", code, todo)
	}
	if slices.ContainsFunc(c.pedidos, func(p string) bool { return strings.HasSuffix(p, "/projects/empty") || p == "POST /oauth/token" }) {
		t.Errorf("no debía crear ni canjear: %q", c.pedidos)
	}

	c.falta = false
	for rechazo, quiere := range map[string]int{"invalid_grant": salidaSesion, "invalid_scope": salidaPermiso} {
		c.rechaza, c.ordenesJig = rechazo, nil
		if code, todo := c.corre(bien, c.args()...); code != quiere || len(c.ordenesJig) != 0 {
			t.Errorf("%s: %d %s %q", rechazo, code, todo, c.ordenesJig)
		}
	}
}
