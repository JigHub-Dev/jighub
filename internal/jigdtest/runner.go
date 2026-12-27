package jigdtest

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const runnerIssuer = "https://jigdtest.invalid"

// runnerIDs son los dos runners de prueba, cada uno de una persona distinta: jig no revierte con la palabra de uno solo, pide que
// otro confirme que el árbol falla con el cambio y pasa sin él.
var runnerIDs = []string{"runner:jigdtest", "runner:jigdtest-2"}

// runnerAccess es lo que necesitan los runners de prueba para entrar por la red: la dirección, el certificado y la clave que firma
// sus tokens.
type runnerAccess struct {
	url, cert string
	addr      string
	key       ed25519.PrivateKey
}

// Runner hace que el jigd de prueba atienda además por la red a un runner de prueba, que se lanza con StartRunner. No admite otro
// `[net]` en Config.
func Runner() Option { return func(o *options) { o.runner = true } }

func newRunnerAccess(t testing.TB, home string) (*runnerAccess, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "jigdtest"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &ec.PublicKey, ec)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	jwks, _ := json.Marshal(map[string]any{"keys": []map[string]string{{"kty": "OKP", "crv": "Ed25519", "x": b64(pub), "kid": "jigdtest", "use": "sig", "alg": "Ed25519"}}})
	cert, certKey, set := filepath.Join(home, "cert.pem"), filepath.Join(home, "key.pem"), filepath.Join(home, "jwks.json")
	for path, data := range map[string][]byte{
		cert:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		certKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), // idioma: no (solo pruebas)
		set:     jwks,
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	url := "https://" + addr
	return &runnerAccess{url: url, cert: cert, addr: addr, key: key}, fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q

[auth.issuers.jigdtest]
iss = %q
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 3600
require_client_id = true
`, addr, cert, certKey, url, runnerIssuer, url, "file://"+set)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// StartRunner lanza dos `jig runner` contra este jigd (pide Runner en Start) y los apaga al terminar la prueba. Sirven los
// proyectos que existan ahora: uno creado después lo recogen en su siguiente pregunta, que puede tardar 25 s.
func (s *Server) StartRunner() {
	s.t.Helper()
	a := s.runner
	if a == nil {
		s.t.Fatal("jigdtest: StartRunner pide Runner() en Start") // idioma: no (solo pruebas)
	}
	// Un proyecto sin organización necesita que el administrador deje entrar a cada runner.
	var names struct {
		Projects []string `json:"projects"`
	}
	s.decode(s.Call("projects", nil), &names)
	for _, p := range names.Projects {
		for _, id := range runnerIDs {
			_, err := s.Request("runner_allow", map[string]any{"project": p, "id": id, "issuer": runnerIssuer})
			if err != nil {
				s.t.Fatal(err) // idioma: no (solo pruebas)
			}
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := tls.Dial("tcp", a.addr, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("jigd no escucha por la red: %v\n%s", err, s.Log()) // idioma: no (solo pruebas)
		}
	}
	for i, id := range runnerIDs {
		s.startRunner(a, id, fmt.Sprintf("persona-%d", i+1))
	}
}

// startRunner lanza el runner id, del que responde esa persona, con su propia clave y su propia carpeta.
func (s *Server) startRunner(a *runnerAccess, id, responsible string) {
	s.t.Helper()
	cli := CLI(s.t)
	name := strings.TrimPrefix(id, "runner:")
	dir := filepath.Join(s.Home, name)
	keyCmd := exec.Command(cli, "runner", "key", "--dir", dir)
	keyCmd.Env = s.env()
	jkt, err := keyCmd.Output()
	if err != nil {
		s.t.Fatalf("jig runner key: %v", err) // idioma: no (solo pruebas)
	}
	now := time.Now().Unix()
	head, _ := json.Marshal(map[string]any{"typ": "at+jwt", "alg": "Ed25519", "kid": "jigdtest"})
	claims, _ := json.Marshal(map[string]any{"iss": runnerIssuer, "aud": a.url, "sub": id, "client_id": "jig-runner", "scope": "all:run",
		"responsible": responsible, "cnf": map[string]string{"jkt": strings.TrimSpace(string(jkt))}, "iat": now, "exp": now + 3500,
		"jti": b64([]byte(s.Home + id))})
	signing := b64(head) + "." + b64(claims)
	token := filepath.Join(s.Home, name+".token")
	if err := os.WriteFile(token, []byte(signing+"."+b64(ed25519.Sign(a.key, []byte(signing)))), 0o600); err != nil {
		s.t.Fatal(err) // idioma: no (solo pruebas)
	}
	logf, err := os.Create(filepath.Join(s.Home, name+".log"))
	if err != nil {
		s.t.Fatal(err) // idioma: no (solo pruebas)
	}
	cmd := exec.Command(cli, "runner", a.url, "--token-file", token, "--ca", a.cert, "--dir", dir)
	cmd.Env, cmd.Stdout, cmd.Stderr = s.env(), logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // con lo que haya lanzado
	if err := cmd.Start(); err != nil {
		s.t.Fatalf("arrancando el runner: %v", err) // idioma: no (solo pruebas)
	}
	s.t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		logf.Close()
		if s.t.Failed() {
			b, _ := os.ReadFile(logf.Name())
			s.t.Logf("registro de %s:\n%s", id, b) // idioma: no (solo pruebas)
		}
	})
}

// Verify pide la batería completa del tronco ("" es principal) y espera a que el runner termine con ella. No falla si el resultado
// es rojo: eso lo comprueba quien llama.
func (s *Server) Verify(project, trunk string) {
	s.t.Helper()
	args := map[string]any{"project": project}
	if trunk != "" {
		args["trunk"] = trunk
	}
	full := map[string]any{"full": true}
	for k, v := range args {
		full[k] = v
	}
	var asked struct {
		Rounds uint64 `json:"rounds"`
	}
	s.decode(s.Call("verify_now", full), &asked)
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var st struct {
			Rounds     uint64          `json:"rounds"`
			Running    json.RawMessage `json:"running"`
			FullQueued bool            `json:"full_queued"`
			Unverified uint64          `json:"unverified"`
			Jobs       []any           `json:"jobs"`
		}
		raw := s.Call("verify_status", args)
		s.decode(raw, &st)
		idle := slices.Contains([]string{"", "null"}, string(st.Running)) && !st.FullQueued && len(st.Jobs) == 0
		if idle && (st.Rounds > asked.Rounds || st.Unverified == 0) {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("el verificador no terminó: %s\n%s", raw, s.Log()) // idioma: no (solo pruebas)
		}
	}
}
