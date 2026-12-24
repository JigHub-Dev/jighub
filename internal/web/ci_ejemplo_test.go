package web_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/config"
	"jighub/internal/store"
)

// Los ejemplos de CI que se enseñan para copiar, ejecutados tal como están con bash, curl y jq contra el servidor de pruebas. El
// texto sale de la pantalla y de los documentos: si un ejemplo deja de servir, o deja de decir la verdad sobre su token, falla.

const ciJigdAud = "https://jigd.example.com"

// ciIdP es la plataforma de CI de mentira: emisor OIDC con su JWKS y la dirección donde un trabajo de GitHub pide su token.
type ciIdP struct {
	srv *httptest.Server
	key *ecdsa.PrivateKey
}

func newCIIdP(t *testing.T) *ciIdP {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &ciIdP{key: key}
	b64 := base64.RawURLEncoding
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": p.srv.URL, "jwks_uri": p.srv.URL + "/jwks", "authorization_endpoint": p.srv.URL + "/auth",
			"token_endpoint": p.srv.URL + "/token", "response_types_supported": []string{"id_token"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"ES256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{"kty": "EC", "crv": "P-256", "kid": "k1", "use": "sig", "alg": "ES256",
			"x": b64.EncodeToString(key.PublicKey.X.FillBytes(make([]byte, 32))), "y": b64.EncodeToString(key.PublicKey.Y.FillBytes(make([]byte, 32)))}}})
	})
	// Como GitHub Actions: la dirección ya trae parámetros y el trabajo le añade &audience=…
	mux.HandleFunc("/oidc", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer pedir" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": p.token(t, r.URL.Query().Get("audience"))})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

// token firma el token OIDC de un trabajo en la rama main de acme/app.
func (p *ciIdP) token(t *testing.T, aud string) string {
	now := time.Now()
	h, _ := json.Marshal(map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"})
	c, _ := json.Marshal(map[string]any{"iss": p.srv.URL, "sub": "repo:acme/app:ref:refs/heads/main", "aud": aud, "jti": uuid.NewString(),
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()})
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	sum := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, p.key, sum[:])
	if err != nil {
		t.Error(err)
		return ""
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
}

// ciShell ejecuta un trozo de shell copiado. Las direcciones quedan como están escritas: curl lleva localhost:8080 al servidor de
// pruebas por su archivo de configuración, sin tocar el ejemplo.
func ciShell(t *testing.T, e *env, script string, vars ...string) (string, error) {
	t.Helper()
	for _, bin := range []string{"bash", "curl", "jq"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("falta %s para ejecutar el ejemplo", bin)
		}
	}
	ts := httptest.NewServer(e.h)
	defer ts.Close()
	home := t.TempDir()
	rc := "connect-to = \"localhost:8080:" + strings.TrimPrefix(ts.URL, "http://") + "\"\nnoproxy = \"*\"\n"
	if err := os.WriteFile(filepath.Join(home, ".curlrc"), []byte(rc), 0o600); err != nil {
		t.Fatal(err)
	}
	// bash -e, como corre un paso de GitHub Actions si no se le dice otra cosa (sin pipefail).
	cmd := exec.Command("bash", "--noprofile", "--norc", "-e", "-c", script)
	cmd.Dir = home
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CURL_HOME=" + home}, vars...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// ciSnippets saca de la pantalla los dos ejemplos tal como los copia el botón.
func ciSnippets(t *testing.T, page string) (github, gitlab string) {
	t.Helper()
	for _, m := range regexp.MustCompile(`data-copiar="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		switch s := html.UnescapeString(m[1]); {
		case strings.Contains(s, "id-token: write"):
			github = s
		case strings.Contains(s, "id_tokens:"):
			gitlab = s
		}
	}
	if github == "" || gitlab == "" {
		t.Fatal("la pantalla no trae los dos ejemplos")
	}
	return github, gitlab
}

// ciBlock es el shell que hay bajo la línea marker de un YAML, sin su sangría.
func ciBlock(t *testing.T, yaml, marker string) string {
	t.Helper()
	_, rest, ok := strings.Cut(yaml, marker+"\n")
	if !ok {
		t.Fatalf("el ejemplo no tiene %q: %s", marker, yaml)
	}
	lines := strings.Split(rest, "\n")
	indent := len(lines[0]) - len(strings.TrimLeft(lines[0], " "))
	for i, l := range lines {
		if len(l) >= indent {
			lines[i] = l[indent:]
		}
	}
	return strings.Join(lines, "\n")
}

func ciDoc(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEjemplosDeIdentidadDeCI(t *testing.T) {
	idp := newCIIdP(t)
	e := newEnv(t, func(c *config.Config) { c.JigdAudiences = []string{ciJigdAud}; c.SSOAllowPrivate = true })
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	proj, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"ci-bot"}, "nombre": {"Bot de CI"}, "responsable": {"yo"}}), 303)
	bot, err := e.q.GetUserByHandle(ctx, "ci-bot")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	// La política con los permisos que el formulario trae marcados.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/ci", url.Values{"nombre": {"Checks desde main"}, "emisor": {"custom"}, "emisor_url": {idp.srv.URL},
		"audiencia": {origin}, "sub": {"repo:acme/app:ref:refs/heads/main"}, "agente": {"ci-bot"}, "permiso": {"project.read"}, "segundos": {"300"}}), 303)

	page := expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "Es un token para", "no para la API de jighub", "exija DPoP")
	github, gitlab := ciSnippets(t, page)

	// El documento enseña los mismos ejemplos, con sus nombres de muestra. Donde el árbol no lo trae, quedan los de la pantalla.
	if _, err := os.Stat(filepath.Join("..", "..", "docs", "CUENTAS-Y-PERMISOS.md")); !os.IsNotExist(err) {
		doc := ciDoc(t, "CUENTAS-Y-PERMISOS.md")
		named := strings.NewReplacer("https://jighub.example.com", origin, "jighub_org=acme", "jighub_org="+org.Slug, "jighub_project=app", "jighub_project=jig")
		for _, s := range []string{github, gitlab} {
			if !strings.Contains(named.Replace(doc), s) {
				t.Errorf("docs/CUENTAS-Y-PERMISOS.md no trae el mismo ejemplo que la pantalla:\n%s", s)
			}
		}
	}

	// GitHub Actions: el paso entero; el token queda en el archivo de entorno del trabajo.
	envFile := filepath.Join(t.TempDir(), "github_env")
	out, err := ciShell(t, e, ciBlock(t, github, "run: |"), "ACTIONS_ID_TOKEN_REQUEST_TOKEN=pedir", "ACTIONS_ID_TOKEN_REQUEST_URL="+idp.srv.URL+"/oidc?v=1", "GITHUB_ENV="+envFile)
	if err != nil {
		t.Fatalf("GitHub Actions: %v\n%s", err, out)
	}
	written, _ := os.ReadFile(envFile)
	tok, ok := strings.CutPrefix(strings.TrimSpace(string(written)), "JIGD_TOKEN=")
	if !ok {
		t.Fatalf("GITHUB_ENV sin JIGD_TOKEN: %q", written)
	}
	checkCIToken(t, e, tok)

	// GitLab CI: el guion entero; después se mira la variable que deja.
	out, err = ciShell(t, e, ciBlock(t, gitlab, "- |")+"\nprintf '\\nTOKEN=%s\\n' \"$JIGD_TOKEN\"", "JIGHUB_OIDC="+idp.token(t, origin))
	if err != nil {
		t.Fatalf("GitLab CI: %v\n%s", err, out)
	}
	_, tok, _ = strings.Cut(out, "\nTOKEN=")
	checkCIToken(t, e, strings.TrimSpace(tok))
}

// checkCIToken comprueba lo que la pantalla dice del token: es para jigd, sin las comprobaciones, y la API no lo acepta.
func checkCIToken(t *testing.T, e *env, tok string) {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("no es un JWT: %d partes", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Aud   string `json:"aud"`
		Scope string `json:"scope"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Aud != ciJigdAud || !strings.HasSuffix(c.Scope, ":read") || strings.Contains(c.Scope, " ") {
		t.Errorf("token: aud %q, scope %q", c.Aud, c.Scope)
	}
	if code, body := e.api(t, "/api/v1/user", tok); code != http.StatusUnauthorized {
		t.Errorf("la API aceptó el token del canje (%d %v): la pantalla y los documentos dicen que no", code, body)
	}
}

// Con DPoP exigido (compose, Helm y el instalador de Linux) curl no puede canjear: el paso tiene que fallar, no seguir en verde con
// la variable vacía.
func TestEjemplosDeIdentidadDeCIConDPoP(t *testing.T) {
	idp := newCIIdP(t)
	e := newEnv(t, func(c *config.Config) {
		c.JigdAudiences, c.SSOAllowPrivate, c.RequireDPoP = []string{ciJigdAud}, true, true
	})
	e.login(t)
	github, gitlab := ciSnippets(t, expect(t, e.get(t, "/equipo/jig/ajustes/ci"), 200, "aquí estos ejemplos fallan"))
	envFile := filepath.Join(t.TempDir(), "github_env")
	out, err := ciShell(t, e, ciBlock(t, github, "run: |"), "ACTIONS_ID_TOKEN_REQUEST_TOKEN=pedir", "ACTIONS_ID_TOKEN_REQUEST_URL="+idp.srv.URL+"/oidc?v=1", "GITHUB_ENV="+envFile)
	if written, _ := os.ReadFile(envFile); err == nil || len(written) != 0 || !strings.Contains(out, "400") {
		t.Errorf("GitHub Actions: err %v, GITHUB_ENV %q\n%s", err, written, out)
	}
	out, err = ciShell(t, e, ciBlock(t, gitlab, "- |"), "JIGHUB_OIDC="+idp.token(t, origin))
	if err == nil || !strings.Contains(out, "400") {
		t.Errorf("GitLab CI: err %v\n%s", err, out)
	}
}

// El camino que sí reporta comprobaciones: los curl de docs/API.md con el token de un agente.
func TestEjemploDeComprobacionesDeLaAPI(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	proj, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"ci-bot"}, "nombre": {"Bot de CI"}, "responsable": {"yo"}}), 303)
	bot, err := e.q.GetUserByHandle(ctx, "ci-bot")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: proj.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.cpost(t, "/ajustes/agentes/ci-bot/tokens", url.Values{"nombre": {"CI"}, "dias": {"7"}, "permiso": {"project.read", "project.checks"}, "alcance": {"todos"}}), 200, "Token «CI»")

	var script string
	for _, m := range regexp.MustCompile("(?s)```sh\n(.*?)```").FindAllStringSubmatch(ciDoc(t, "API.md"), -1) {
		if strings.Contains(m[1], "changes/$TX/checks") {
			script = m[1]
		}
	}
	if script == "" {
		t.Fatal("docs/API.md ya no trae el ejemplo de comprobaciones")
	}
	// Solo cambian los nombres de muestra; curl no falla ante un 4xx en este ejemplo, así que se mira lo que quedó guardado.
	script = strings.NewReplacer("https://jighub.example.com", origin, "/acme/web/", "/"+org.Slug+"/jig/").Replace(script)
	out, err := ciShell(t, e, script, "TX=1", "JIGHUB_TOKEN="+tokenRe.FindString(b))
	if err != nil {
		t.Fatalf("docs/API.md: %v\n%s", err, out)
	}
	code, got := e.api(t, "/api/v1/projects/"+org.Slug+"/jig/changes/1/checks", tokenRe.FindString(b))
	list, _ := got["data"].([]any)
	if code != http.StatusOK || len(list) != 1 {
		t.Fatalf("comprobaciones: %d %v\nsalida: %s", code, got, out)
	}
	if c, _ := list[0].(map[string]any); c["name"] != "ci/build" || c["state"] != "success" {
		t.Errorf("comprobación: %v", list[0])
	}
}
