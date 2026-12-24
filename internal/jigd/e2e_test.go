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
	"path/filepath"
	"slices"
	"strings"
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
`, port, certFile, keyFile, public, public, jwksLine)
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

	// Un proyecto de prueba, creado por el socket local.
	jd.Create("e2e", map[string]string{"README.md": "# e2e\n\nhola por red\n", "docs/a.txt": "a\n"})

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

	// SSE: un solo flujo para todos los proyectos. Se corta, pasan cosas, y al volver con el cursor no falta nada de ninguno.
	e2eStream(t, c, jd)
}

// e2eStream corre el flujo de todos los proyectos contra ese jigd: en vivo con dos proyectos, y retomado tras un corte durante el
// que entra un cambio en cada uno, se crea un proyecto, se borra otro y otro se borra y se vuelve a crear.
func e2eStream(t *testing.T, c *jigd.Client, jd *jigdtest.Server) {
	t.Helper()
	probe, opened := context.WithTimeout(context.Background(), 10*time.Second)
	defer opened()
	if _, err := c.StreamAll(probe, "", opened, func(jigd.Event) error { return nil }); errors.Is(err, jigd.ErrNoAllStream) {
		t.Logf("sin probar el flujo de eventos: %v; hace falta subir scripts/jig/JIG_VERSION", err)
		return
	}
	for _, p := range []string{"flujo-a", "flujo-b", "flujo-borrado", "flujo-recreado"} {
		jd.Create(p, map[string]string{"README.md": p + "\n"})
	}
	// follow lee el flujo desde cursor hasta que llegó todo lo pedido (proyecto:tipo, con :@N si es un land) y devuelve dónde quedó.
	follow := func(cursor string, opened func(), want func() []string) (string, []string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var seen []string
		missing := func() (out []string) {
			for _, w := range want() {
				if !slices.Contains(seen, w) {
					out = append(out, w)
				}
			}
			return out
		}
		last, err := c.StreamAll(ctx, cursor, opened, func(e jigd.Event) error {
			// jigd anota en el diario cada acceso por red (`access`): no cuenta.
			if e.Type != "access" {
				key := e.Project + ":" + e.Type
				if e.Tx != 0 {
					key += fmt.Sprintf(":%d", e.Tx)
				}
				seen = append(seen, key)
			}
			if len(missing()) == 0 {
				return errDone
			}
			return nil
		})
		if left := missing(); len(left) != 0 {
			t.Fatalf("faltan %v por el flujo (terminó con %v): %v", left, err, seen)
		}
		return last, seen
	}
	landed := func(project, motive, file string) string {
		t.Helper()
		return fmt.Sprintf("%s:land_entered:%d", project, jd.Land(project, "", motive, map[string]string{file: project + "\n"}))
	}
	// En vivo: el cambio de dos proyectos distintos llega por la misma conexión. El evento que cierra la lectura (errDone) no
	// avanza el cursor, así que se repite al volver.
	var live []string
	cursor, _ := follow("", func() {
		live = []string{landed("flujo-a", "en vivo", "vivo.txt"), landed("flujo-b", "en vivo", "vivo.txt")}
	}, func() []string { return live })
	if cursor == "" || len(live) != 2 {
		t.Fatal("el flujo no dejó cursor o no llegó a abrir")
	}
	// Cortado: nadie escucha.
	a := landed("flujo-a", "durante el corte", "corte.txt")
	b := landed("flujo-b", "durante el corte", "corte.txt")
	jd.Create("flujo-nuevo", map[string]string{"README.md": "nuevo\n"})
	n := landed("flujo-nuevo", "durante el corte", "corte.txt")
	jd.Call("project_delete", map[string]any{"project": "flujo-borrado", "confirm": "flujo-borrado"})
	jd.Call("project_delete", map[string]any{"project": "flujo-recreado", "confirm": "flujo-recreado"})
	jd.Create("flujo-recreado", map[string]string{"README.md": "otra vez\n"})
	r := landed("flujo-recreado", "durante el corte", "corte.txt")
	_, seen := follow(cursor, nil, func() []string {
		return []string{a, b, n, r, "flujo-nuevo:reset", "flujo-borrado:reset", "flujo-recreado:reset"}
	})
	t.Logf("retomado desde %s: %v", cursor, seen)

	// En duda mientras estaba cortado: de lo suyo solo llega que algo pasó, lo de los demás entero.
	c.SetHeld([]string{"flujo-a"})
	defer c.SetHeld(nil)
	_, seen = follow(cursor, nil, func() []string { return []string{b, n, r} })
	for _, s := range seen {
		if strings.HasPrefix(s, "flujo-a:") && s != "flujo-a:reset" {
			t.Fatalf("un nombre en duda no sale: %v", seen)
		}
	}
}

var errDone = errors.New("ya llegó lo que se esperaba")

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
