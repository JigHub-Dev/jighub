package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"

	"jighub/internal/jigdtest"
)

var b64 = base64.RawURLEncoding

// ---------- polling ----------

// eventually sondea cada 100 ms hasta que fn devuelva "" (todo bien) o se acabe el tiempo; entonces falla con lo último que dijo fn.
func eventually(t *testing.T, timeout time.Duration, what string, fn func() string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for {
		if last = fn(); last == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: no ocurrió en %s; último estado: %s", what, timeout, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ---------- jigd y la CLI ----------

// jigdEnv es un jigd real propio (internal/jigdtest) y su CLI. Nunca toca ~/.jig ni el jigd de uso.
type jigdEnv struct {
	*jigdtest.Server
	t    *testing.T
	jig  string // ruta de la CLI
	flag string // archivo que, si existe, hace fallar la verificación de un árbol que contenga BAD
}

func startJigd(t *testing.T) *jigdEnv {
	t.Helper()
	s := jigdtest.Start(t)
	return &jigdEnv{Server: s, t: t, jig: jigdtest.CLI(t), flag: filepath.Join(s.Home, "flag")}
}

// run ejecuta la CLI de jig contra el jigd de prueba y devuelve su salida combinada.
func (e *jigdEnv) run(dir, stdin string, args ...string) (string, error) {
	return e.Run(e.jig, dir, stdin, args...)
}

func (e *jigdEnv) must(dir, stdin string, args ...string) string {
	e.t.Helper()
	out, err := e.run(dir, stdin, args...)
	if err != nil {
		e.t.Fatalf("jig %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// start abre una carpeta de trabajo y devuelve su ruta (la primera línea de la salida).
func (e *jigdEnv) start(task, project string) string {
	e.t.Helper()
	out := e.must("", "", "start", task, "--project", project)
	return strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
}

// verify pide la verificación de la punta y espera su resultado. No falla si el resultado es rojo: eso lo comprueba quien llama.
func (e *jigdEnv) verify(project string) string {
	e.t.Helper()
	out, _ := e.run("", "", "verify", "--now", "--wait", "--project", project)
	return out
}

// ---------- cliente HTTP con sesión ----------

type client struct {
	t    *testing.T
	base string // http://localhost:PUERTO (el origen que conoce jighub)
	http *http.Client
}

// newClient devuelve un navegador mínimo: guarda cookies, no sigue redirecciones (se comprueban a mano) y conecta siempre
// a 127.0.0.1:port aunque la URL diga localhost (las passkeys están ligadas al nombre `localhost`).
func newClient(t *testing.T, base, addr string) *client {
	jar, _ := cookiejar.New(nil)
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", addr)
	}}
	t.Cleanup(tr.CloseIdleConnections)
	return &client{t: t, base: base, http: &http.Client{
		Jar: jar, Transport: tr, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type resp struct {
	Code   int
	Body   string
	Header http.Header
}

func (c *client) do(method, path string, body io.Reader, ctype string, hdr map[string]string) resp {
	c.t.Helper()
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", c.base) // jighub rechaza escrituras de otro origen
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return resp{Code: r.StatusCode, Body: string(b), Header: r.Header}
}

func (c *client) get(path string) resp { c.t.Helper(); return c.do(http.MethodGet, path, nil, "", nil) }

func (c *client) getWith(path string, hdr map[string]string) resp {
	c.t.Helper()
	return c.do(http.MethodGet, path, nil, "", hdr)
}

func (c *client) form(path string, v url.Values) resp {
	c.t.Helper()
	return c.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", nil)
}

func (c *client) postJSON(path string, v any) resp {
	c.t.Helper()
	b, _ := json.Marshal(v)
	return c.do(http.MethodPost, path, bytes.NewReader(b), "application/json", nil)
}

func (c *client) postRaw(path string, body []byte) resp {
	c.t.Helper()
	return c.do(http.MethodPost, path, bytes.NewReader(body), "application/json", nil)
}

func (r resp) location() string { return r.Header.Get("Location") }

// ---------- autenticador de software (passkey ES256, sin attestation, credencial descubrible) ----------

type authenticator struct {
	key     *ecdsa.PrivateKey
	credID  []byte
	counter uint32
	origin  string
	rpID    string
}

func newAuthenticator(t *testing.T, origin, rpID string) *authenticator {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &authenticator{key: k, credID: id, origin: origin, rpID: rpID}
}

func (a *authenticator) rpHash() []byte {
	h := sha256.Sum256([]byte(a.rpID))
	return h[:]
}

func (a *authenticator) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

// create construye la respuesta de `navigator.credentials.create` con attestation «none».
func (a *authenticator) create(t *testing.T, challenge string) []byte {
	t.Helper()
	cose, err := cbor.Marshal(map[int]any{
		1: 2, 3: -7, -1: 1,
		-2: a.key.PublicKey.X.FillBytes(make([]byte, 32)),
		-3: a.key.PublicKey.Y.FillBytes(make([]byte, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	var ad bytes.Buffer
	ad.Write(a.rpHash())
	ad.WriteByte(0x01 | 0x04 | 0x40) // UP, UV, AT
	ad.Write([]byte{0, 0, 0, 0})
	ad.Write(make([]byte, 16)) // aaguid
	_ = binary.Write(&ad, binary.BigEndian, uint16(len(a.credID)))
	ad.Write(a.credID)
	ad.Write(cose)
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": ad.Bytes()})
	body, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", challenge)),
			"attestationObject": b64.EncodeToString(att),
		},
		"clientExtensionResults": map[string]any{},
	})
	return body
}

// get construye la respuesta de `navigator.credentials.get` (con tamper, una firma alterada).
func (a *authenticator) get(t *testing.T, challenge string, userHandle []byte, tamper bool) []byte {
	t.Helper()
	a.counter++
	var ad bytes.Buffer
	ad.Write(a.rpHash())
	ad.WriteByte(0x01 | 0x04)
	_ = binary.Write(&ad, binary.BigEndian, a.counter)
	cd := a.clientData("webauthn.get", challenge)
	cdh := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad.Bytes()...), cdh[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	if tamper {
		sig[len(sig)-1] ^= 0xff
	}
	body, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(ad.Bytes()),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(userHandle),
		},
		"clientExtensionResults": map[string]any{},
	})
	return body
}

// ceremony saca de la respuesta de `*/inicio` el desafío y el identificador de usuario (`publicKey.user.id`, solo al registrar).
func ceremony(t *testing.T, body string) (challenge string, userID []byte) {
	t.Helper()
	var v struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			User      struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil || v.PublicKey.Challenge == "" {
		t.Fatalf("respuesta de ceremonia ilegible (%v): %s", err, body)
	}
	if v.PublicKey.User.ID != "" {
		userID, _ = b64.DecodeString(v.PublicKey.User.ID)
	}
	return v.PublicKey.Challenge, userID
}
