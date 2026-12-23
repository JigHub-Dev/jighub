package jigd_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Estas pruebas hablan con jigd a mano, sin jigd.Client: así ninguna comprobación del cliente de jighub tapa lo que jigd
// contestaría a `jig git export`, que entra por el proxy sin pasar por jighub.

// redBundle es un jigd por red y la clave DPoP de quien le pide.
type redBundle struct {
	t      *testing.T
	jd     *jigdtest.Server
	emisor scopedAuth
	web    *http.Client
	public string
	clave  ed25519.PrivateKey
	jwk    map[string]string
	jkt    string
}

type respuesta struct {
	status int
	raw    string
	OK     bool `json:"ok"`
	Result struct {
		Tip     uint64 `json:"tip"`
		Size    int64  `json:"size"`
		EOF     bool   `json:"eof"`
		Content string `json:"content_base64"`
	} `json:"result"`
	Error struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details"`
	} `json:"error"`
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// nuevoRedBundle arranca el jigd. Se salta si no entrega la historia git (jig @306; en v301, desde v301@23).
func nuevoRedBundle(t *testing.T) *redBundle {
	t.Helper()
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	pem, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	raices := x509.NewCertPool()
	raices.AppendCertsFromPEM(pem)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwk := map[string]string{"kty": "OKP", "crv": "Ed25519", "x": b64url(pub)}
	huella := sha256.Sum256(fmt.Appendf(nil, `{"crv":%q,"kty":%q,"x":%q}`, jwk["crv"], jwk["kty"], jwk["x"]))
	r := &redBundle{t: t, jd: jd, public: public, clave: priv, jwk: jwk, jkt: b64url(huella[:]),
		emisor: scopedAuth{keys: keys, aud: public, ana: ana},
		web:    &http.Client{Timeout: 10 * time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: raices, MinVersion: tls.VersionTLS12}}}}
	sonda := r.pide("all:read", "git_bundle", nil)
	if strings.HasPrefix(sonda.Error.Message, "operación desconocida") {
		t.Skip("este jigd no tiene la operación git_bundle (jig @306): corre con uno que la traiga, JIGHUB_E2E_JIGD")
	}
	if sonda.Error.Code != "InvalidArgument" {
		t.Fatalf("la sonda de git_bundle: %d %s", sonda.status, sonda.raw)
	}
	return r
}

// envia hace `POST /v1/<op>`; sin token, como quien no tiene cuenta.
func (r *redBundle) envia(token, op string, args map[string]any) respuesta {
	r.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"id": "a1", "op": op, "args": args})
	if err != nil {
		r.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, r.public+"/v1/"+op, bytes.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		hdr, _ := json.Marshal(map[string]any{"typ": "dpop+jwt", "alg": "Ed25519", "jwk": r.jwk})
		jti := make([]byte, 16)
		_, _ = rand.Read(jti)
		ath := sha256.Sum256([]byte(token))
		claims, _ := json.Marshal(map[string]any{"jti": b64url(jti), "htm": http.MethodPost, "htu": r.public + "/v1/" + op,
			"iat": time.Now().Unix(), "ath": b64url(ath[:])})
		firmado := b64url(hdr) + "." + b64url(claims)
		req.Header.Set("Authorization", "DPoP "+token)
		req.Header.Set("DPoP", firmado+"."+b64url(ed25519.Sign(r.clave, []byte(firmado))))
	}
	resp, err := r.web.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	out := respuesta{status: resp.StatusCode, raw: string(raw)}
	_ = json.Unmarshal(raw, &out)
	return out
}

// token emite uno con ese alcance; pide lo usa una vez.
func (r *redBundle) token(alcance string) string {
	r.t.Helper()
	emisor := r.emisor
	emisor.grant = func(string) string { return alcance }
	tok, _, err := emisor.Token(context.Background(), jigd.TokenRequest{JKT: r.jkt})
	if err != nil {
		r.t.Fatal(err)
	}
	return tok
}

func (r *redBundle) pide(alcance, op string, args map[string]any) respuesta {
	r.t.Helper()
	return r.envia(r.token(alcance), op, args)
}

// baja pide la historia entera por trozos y la deja en un archivo.
func (r *redBundle) baja(alcance, project string) (tip uint64, path string) {
	r.t.Helper()
	var data []byte
	args := map[string]any{"project": project, "length": 1 << 20}
	for {
		p := r.pide(alcance, "git_bundle", args)
		if !p.OK {
			r.t.Fatalf("%s: quien puede leer no la baja: %d %s", project, p.status, p.raw)
		}
		trozo, err := base64.StdEncoding.DecodeString(p.Result.Content)
		if err != nil || len(trozo) == 0 {
			r.t.Fatalf("%s: trozo vacío o ilegible: %v", project, err)
		}
		data = append(data, trozo...)
		tip = p.Result.Tip
		if p.Result.EOF {
			if int64(len(data)) != p.Result.Size {
				r.t.Fatalf("%s: llegaron %d bytes de %d", project, len(data), p.Result.Size)
			}
			break
		}
		args["tip"], args["offset"] = tip, len(data)
	}
	path = filepath.Join(r.t.TempDir(), "h.bundle")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		r.t.Fatal(err)
	}
	return tip, path
}

// negativa exige que la respuesta se niegue sin dar contenido y la devuelve con el nombre del proyecto tapado, para comparar
// la de uno que existe con la de uno que no.
func (r *redBundle) negativa(p respuesta, project string) string {
	r.t.Helper()
	if p.OK || p.status < 400 || strings.Contains(p.raw, "content_base64") {
		r.t.Fatalf("%s: se esperaba una negativa de jigd: %d %.300s", project, p.status, p.raw)
	}
	return fmt.Sprintf("%d %s", p.status, strings.ReplaceAll(p.raw, project, "X"))
}

// Contra un jigd real: quién no puede bajar la historia git de un proyecto, que lo que se le contesta no diga si el proyecto
// existe, y que quien pierde el acceso no reciba el trozo siguiente.
func TestRealBundleAtaque(t *testing.T) {
	r := nuevoRedBundle(t)
	secreto := strings.Repeat("contenido que no sale sin permiso\n", 200)
	r.jd.Create("cerrado", map[string]string{"a.txt": secreto})
	r.jd.Create("abierto", map[string]string{"a.txt": secreto})
	r.jd.Call("project_access", map[string]any{"project": "abierto", "public": true})

	// La preparación vale: quien puede leer la baja entera, también de un proyecto público.
	for _, p := range []string{"cerrado", "abierto"} {
		if tip, _ := r.baja("project:"+p+":read", p); tip != 1 {
			t.Fatalf("%s: bajó hasta @%d", p, tip)
		}
	}

	fuera := map[string]string{
		"sin alcance":             "",
		"extraño con lo suyo":     "project:suyo:read project:suyo:land",
		"token de otro proyecto":  "project:suyo:*",
		"runner del proyecto":     "project:cerrado:run project:abierto:run",
		"runner de todos":         "all:run",
		"solo entrar, sin leer":   "project:cerrado:land project:abierto:land",
		"solo anotar y aprobar":   "project:cerrado:note project:cerrado:approve project:abierto:note",
		"otra operación de clase": "project:cerrado:log project:abierto:log",
	}
	for quien, alcance := range fuera {
		for _, extra := range []map[string]any{{}, {"tip": 1, "offset": 10, "length": 10}} {
			pide := func(project string) (respuesta, string) {
				args := map[string]any{"project": project}
				for k, v := range extra {
					args[k] = v
				}
				p := r.pide(alcance, "git_bundle", args)
				return p, r.negativa(p, project)
			}
			e, fantasma := pide("fantasma")
			if e.Error.Code != "Forbidden" {
				t.Errorf("%s: %s, se esperaba Forbidden", quien, e.Error.Code)
			}
			for _, p := range []string{"cerrado", "abierto"} {
				if _, real := pide(p); real != fantasma {
					t.Errorf("%s: la respuesta de «%s» delata que existe:\n%s\n%s", quien, p, real, fantasma)
				}
			}
		}
	}

	// Sin cuenta: ni siquiera de un proyecto público, que sí se puede clonar.
	if p := r.envia("", "log", map[string]any{"project": "abierto"}); !p.OK {
		t.Fatalf("«abierto» no quedó público: %d %s", p.status, p.raw)
	}
	sinCuenta := func(project string) (int, string) {
		p := r.envia("", "git_bundle", map[string]any{"project": project})
		return p.status, r.negativa(p, project)
	}
	codigo, fantasma := sinCuenta("fantasma")
	if codigo != http.StatusUnauthorized {
		t.Errorf("sin cuenta: %d, se esperaba 401", codigo)
	}
	for _, p := range []string{"cerrado", "abierto"} {
		if _, real := sinCuenta(p); real != fantasma {
			t.Errorf("sin cuenta, «%s» delata que existe:\n%s\n%s", p, real, fantasma)
		}
	}

	// Acceso retirado a mitad: el permiso se mira en cada trozo, y el token siguiente ya no lo trae.
	primero := r.pide("project:cerrado:read", "git_bundle", map[string]any{"project": "cerrado", "length": 64})
	if data, err := base64.StdEncoding.DecodeString(primero.Result.Content); !primero.OK || err != nil || len(data) != 64 || primero.Result.Size <= 64 {
		t.Fatalf("primer trozo de 64 bytes: %d %s", primero.status, primero.raw)
	}
	resto := map[string]any{"project": "cerrado", "tip": primero.Result.Tip, "offset": 64, "length": 64}
	despues := r.pide("project:suyo:read", "git_bundle", resto)
	r.negativa(despues, "cerrado")
	if despues.Error.Code != "Forbidden" {
		t.Errorf("tras retirar el acceso: %s, se esperaba Forbidden", despues.Error.Code)
	}

	// Rutas privadas: ni quien lee el proyecto se las lleva por Git, y a un extraño no le dicen nada.
	r.jd.Create("conrutas", map[string]string{"jig.toml": "[export]\nprivate = [\"interno/**\"]\n", "interno/x.txt": "x\n", "a.txt": "a\n"})
	propio := r.pide("project:conrutas:read", "git_bundle", map[string]any{"project": "conrutas"})
	r.negativa(propio, "conrutas")
	if propio.Error.Code != "Forbidden" || !strings.Contains(string(propio.Error.Details), "private_paths") {
		t.Errorf("con rutas privadas: %s", propio.raw)
	}
	real := r.negativa(r.pide("project:suyo:read", "git_bundle", map[string]any{"project": "conrutas"}), "conrutas")
	if nada := r.negativa(r.pide("project:suyo:read", "git_bundle", map[string]any{"project": "fantasma"}), "fantasma"); real != nada {
		t.Errorf("a un extraño, las rutas privadas delatan el proyecto:\n%s\n%s", real, nada)
	}

	// Contenido prohibido por las reglas del servidor, puestas a mitad de una descarga.
	r.jd.Create("concontenido", map[string]string{"plan.md": secreto + "palabra-reservada\n"})
	inicio := r.pide("project:concontenido:read", "git_bundle", map[string]any{"project": "concontenido", "length": 64})
	if !inicio.OK {
		t.Fatalf("antes de la regla: %s", inicio.raw)
	}
	reglas := filepath.Join(r.jd.Home, "export-scan")
	if err := os.MkdirAll(reglas, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reglas, "concontenido.txt"), []byte("palabra-reservada\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{
		{"project": "concontenido"},
		{"project": "concontenido", "tip": inicio.Result.Tip, "offset": 64},
	} {
		p := r.pide("project:concontenido:read", "git_bundle", args)
		r.negativa(p, "concontenido")
		if p.Error.Code != "Forbidden" || !strings.Contains(string(p.Error.Details), "private_content") {
			t.Errorf("con contenido prohibido (%v): %s", args, p.raw)
		}
	}
}

// Un repositorio de 3000 confirmaciones baja entero, por la red y con los límites de fábrica de jigd.
func TestRealBundleHistoriaLarga(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	r := nuevoRedBundle(t)
	home := r.jd.Home
	const total = 3000
	origen := filepath.Join(home, "origen-largo")
	git := func(stdin, dir string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(origen, 0o755); err != nil {
		t.Fatal(err)
	}
	git("", origen, "init", "-q", "-b", "main")
	var s strings.Builder
	for i := 1; i <= total; i++ {
		msg, body := fmt.Sprintf("cambio %d\n", i), fmt.Sprintf("linea %d\n", i)
		fmt.Fprintf(&s, "commit refs/heads/main\ncommitter a <a@example.test> %d +0000\ndata %d\n%sM 644 inline f%d.txt\ndata %d\n%s\n",
			1700000000+i, len(msg), msg, i%50, len(body), body)
	}
	git(s.String(), origen, "fast-import", "--quiet")
	r.jd.Call("git_import", map[string]any{"project": "largo", "repo": origen, "history": true})

	tip, bundle := r.baja("project:largo:read", "largo")
	clon := filepath.Join(t.TempDir(), "clon")
	git("", home, "clone", "-q", "-b", "main", bundle, clon)
	if n := git("", clon, "rev-list", "--count", "HEAD"); tip < total || n != fmt.Sprint(tip) {
		t.Errorf("bajaron %s confirmaciones de un tronco en @%d (se importaron %d)", n, tip, total)
	}
}
