package jigd_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// TestE2EAgainstRealJigd prueba el transporte de red contra un `jigd` real, con su propio hogar temporal y su propio puerto: nunca
// toca ~/.jig ni el jigd de uso. Solo se salta si no hay binario jigd (ver internal/jigdtest). Ver docs/JIGD-POR-RED.md.
func TestE2EAgainstRealJigd(t *testing.T) {
	jigdtest.Binary(t)
	// El emisor se configura con una sola clave, `jwks`: la dirección /.well-known/jwks.json de jighub (HTTPS) o un archivo.
	t.Run("jwks por https", func(t *testing.T) { e2e(t, "https") })
	t.Run("jwks por archivo", func(t *testing.T) { e2e(t, "file") })
}

func e2e(t *testing.T, jwksMode string) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir() // certificados y claves; el hogar de jigd lo pone jigdtest
	jwksLine := ""
	switch jwksMode {
	case "file":
		jwks := filepath.Join(home, "jwks.json")
		jb, _ := json.Marshal(keys.JWKS(ctx))
		if err := os.WriteFile(jwks, jb, 0o644); err != nil {
			t.Fatal(err)
		}
		jwksLine = fmt.Sprintf("jwks = %q", "file://"+jwks)
	default:
		// Un «jighub» de prueba que publica sus claves como el real, con certificado propio que jigd acepta por jwks_ca_file.
		mux := http.NewServeMux()
		mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(keys.JWKS(r.Context()))
		})
		// Certificado de hoja propio (el de httptest es una CA y rustls no lo acepta como certificado de servidor).
		sub := filepath.Join(home, "jwks-tls")
		_ = os.MkdirAll(sub, 0o755)
		ca, jkey := selfSigned(t, sub)
		cert, err := tls.LoadX509KeyPair(ca, jkey)
		if err != nil {
			t.Fatal(err)
		}
		pub := httptest.NewUnstartedServer(mux)
		pub.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		pub.StartTLS()
		t.Cleanup(pub.Close)
		jwksLine = fmt.Sprintf("jwks = %q\njwks_ca_file = %q", pub.URL+"/.well-known/jwks.json", ca)
	}
	certFile, keyFile := selfSigned(t, home)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	public := fmt.Sprintf("https://127.0.0.1:%d", port)
	// Donde jighub clona lo que importa; resuelta, porque jigd compara rutas reales.
	intake, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conf := fmt.Sprintf(`[net]
listen = "127.0.0.1:%d"
tls_cert = %q
tls_key = %q
public_url = %q

[auth.issuers.jighub]
iss = "https://jighub.e2e.test"
audience = %q
%s
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true

[intake]
import_roots = [%q]
`, port, certFile, keyFile, public, public, jwksLine, intake)
	jd := jigdtest.Start(t, jigdtest.Config(conf))
	// El socket ya contesta; la escucha TLS puede tardar un instante más.
	deadline := time.Now().Add(30 * time.Second)
	for {
		conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jigd no escucha por la red: %v\n%s", err, jd.Log())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Un proyecto de prueba, creado por el socket local (la red no hace `import`).
	jd.Import("e2e", map[string]string{"README.md": "# e2e\n\nhola por red\n", "docs/a.txt": "a\n"})

	// En jighub: ana mantiene el proyecto e2e y el que se crea y borra por red.
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "e2e", Name: "E2E"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"e2e", "inventado"} {
		p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: name, Name: name, JigdProject: name, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &ana.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	signed := func(ctx context.Context) context.Context {
		who := authz.ActorOf(ana)
		return jigd.WithIdentity(authz.WithActor(ctx, func() authz.Actor { return who }), jigd.Identity{Handle: ana.Handle})
	}

	issuer := &jigdauth.Issuer{Iss: "https://jighub.e2e.test", Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: certFile, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	if !c.CanStream() {
		t.Fatal("un cliente de red tiene flujo SSE")
	}

	// Lecturas con token y prueba DPoP reales.
	names, err := c.Projects(ctx)
	if err != nil || len(names) != 1 || names[0] != "e2e" {
		t.Fatalf("projects por red: %v %v", names, err)
	}
	lg, err := c.Log(ctx, "e2e", 0, 0, 5)
	if err != nil || lg.Tip != 1 || len(lg.Records) != 1 {
		t.Fatalf("log por red: %+v %v", lg, err)
	}
	for i := 0; i < 2; i++ { // la segunda sale por ETag/304
		sh, err := c.Show(ctx, "e2e", 1)
		if err != nil || sh.Tx != 1 {
			t.Fatalf("show %d: %+v %v", i, sh, err)
		}
	}
	b, info, err := c.ReadFile(ctx, "e2e", 1, "README.md", 1<<20)
	if err != nil || string(b) != "# e2e\n\nhola por red\n" {
		t.Fatalf("el contenido llega en línea por red: %q %+v %v", b, info, err)
	}
	var tree struct {
		Entries []struct{ Name, Kind string } `json:"entries"`
	}
	if err := c.Call(ctx, "tree", map[string]any{"project": "e2e", "tx": 1}, &tree); err != nil || len(tree.Entries) != 2 {
		t.Fatalf("tree por red: %+v %v", tree, err)
	}

	// El alcance se respeta: sin identidad solo se lee; con ella, aprobar llega a jigd (que dice que esa aprobación no existe).
	_, err = c.Approve(ctx, "e2e", "A99", "ana")
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != "Forbidden" {
		t.Fatalf("la identidad de servicio no puede aprobar: %v", err)
	}
	_, err = c.Approve(signed(ctx), "e2e", "A99", "ana")
	if !asErr(err, &je) || je.Code == "Forbidden" || je.Code == "Unauthenticated" {
		t.Fatalf("con el token de ana, aprobar pasa la autenticación y falla por otra cosa: %v", err)
	}
	// Otra audiencia: no vale.
	other := &jigdauth.Issuer{Iss: "https://jighub.e2e.test", Aud: "https://otro"}
	other.SetKeys(keys)
	bad, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: certFile, Auth: other})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.Projects(ctx); !asErr(err, &je) || je.Code != "Unauthenticated" {
		t.Fatalf("un token para otra audiencia no entra: %v", err)
	}

	// Crear, preguntar y borrar por red, con los alcances que jighub pide de verdad.
	made, err := c.ProjectCreate(ctx, "inventado", map[string]string{"README.md": "# inventado\n"}, "ana", "")
	if err != nil || made.Tx != 1 || made.Files != 1 {
		t.Fatalf("project_create por red: %+v %v", made, err)
	}
	if st, err := c.ImportStatus(ctx, "inventado"); err != nil || st.State == "" {
		t.Fatalf("import_status por red: %+v %v", st, err)
	}
	asAna := signed(ctx)
	if _, err := c.ProjectDelete(asAna, "inventado", "otro", "ana"); !asErr(err, &je) || je.Code != "InvalidArgument" {
		t.Fatalf("project_delete sin confirmar bien: %v", err)
	}
	gone, err := c.ProjectDelete(asAna, "inventado", "inventado", "ana")
	if err != nil || (!gone.Backup.Confirmed() && gone.Backup.Raw == "") {
		t.Fatalf("project_delete por red: %+v %v", gone, err)
	}
	if names, err := c.Projects(ctx); err != nil || len(names) != 1 {
		t.Fatalf("tras borrar: %v %v", names, err)
	}

	// jighub no pide `admin` para importar: jigd solo lee del disco las carpetas de `[intake] import_roots`. El mismo nombre, fuera
	// de ellas, se niega; dentro, entra.
	outside := gitRepo(t, t.TempDir())
	if _, err := c.GitImport(ctx, "traido", outside, "main", false); !asErr(err, &je) || je.Code != "Forbidden" {
		t.Fatalf("git_import de fuera de las raíces declaradas: %v", err)
	}
	inside := gitRepo(t, filepath.Join(intake, "repo"))
	if _, err := c.GitImport(ctx, "traido", inside, "main", false); err != nil {
		t.Fatalf("git_import por red: %v", err)
	}

	// SSE: un evento nuevo llega por el flujo sin sondear.
	res, err := c.Events(ctx, "e2e", -1, 0)
	if err != nil {
		t.Fatal(err)
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	got := make(chan jigd.Event, 8)
	done := make(chan error, 1)
	go func() {
		_, err := c.Stream(sctx, "e2e", res.Cursor, func(e jigd.Event) error { got <- e; return nil })
		done <- err
	}()
	time.Sleep(500 * time.Millisecond)
	jd.Call("start", map[string]any{"project": "e2e", "task": "probar el flujo", "agent": "e2e-agente"})
	// jigd anota en el diario cada acceso por red (`access`): se ignoran; lo que importa es que llegue el del trabajo.
	for found := false; !found; {
		select {
		case e := <-got:
			if e.Seq <= res.Cursor {
				t.Fatalf("el flujo repite un evento anterior al cursor: %+v", e)
			}
			found = e.Type == "folder_started"
		case err := <-done:
			t.Fatalf("el flujo terminó sin el evento: %v", err)
		case <-time.After(15 * time.Second):
			t.Fatal("no llegó el evento por SSE")
		}
	}
	cancel()
}

func asErr(err error, target **jigd.Error) bool {
	e, ok := err.(*jigd.Error)
	if ok {
		*target = e
	}
	return ok
}

func selfSigned(t *testing.T, dir string) (certFile, keyFile string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "jigd e2e"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(k)
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	_ = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600)
	return
}

// gitRepo deja en dir un repositorio con una confirmación en `main`.
func gitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=a", "-c", "user.email=a@e", "commit", "-qm", "uno"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}
