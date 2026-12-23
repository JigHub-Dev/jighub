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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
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

	issuer := &jigdauth.Issuer{Iss: "https://jighub.e2e.test", Aud: public, Accounts: q, Authz: authz.New(q), ImportDir: intake}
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

	// Importar, con jigd solo alojando (`host_only`, lo pone jigdtest): jighub firma `all:admin` para la importación que ana pidió y
	// puede pedir, y jigd lee su clon porque está en `[intake] import_roots`.
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	imp := uuid.New()
	if _, err := q.CreateImport(ctx, store.CreateImportParams{ID: imp, OrgID: org.ID, RequestedBy: &ana.ID, SourceUrl: "https://git.example/x.git",
		Slug: "traido", Name: "traido", Visibility: "private", JigdProject: "traido"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.SetImportState(ctx, store.SetImportStateParams{ID: imp, State: onboarding.StImporting}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.NoteImportWrite(ctx, store.NoteImportWriteParams{ImportID: imp, OrgID: org.ID, JigdProject: "traido"}); err != nil {
		t.Fatal(err)
	}
	importing := jigd.WithImport(asAna, imp)
	// Sin decir de qué importación es, el emisor no firma nada y a jigd no llega.
	clone := gitRepo(t, jigd.ImportRepoDir(intake, imp))
	if _, err := c.GitImport(asAna, "traido", clone, "main", false); !errors.As(err, &je) || !strings.Contains(string(je.Details), jigd.ReasonNoRole) {
		t.Fatalf("git_import sin importación: %v", err)
	}
	// Aunque jighub firmara para otra carpeta (un emisor mal configurado), jigd solo lee la de sus raíces.
	elsewhere := t.TempDir()
	wrong := &jigdauth.Issuer{Iss: "https://jighub.e2e.test", Aud: public, Accounts: q, Authz: authz.New(q), ImportDir: elsewhere}
	wrong.SetKeys(keys)
	cw, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: certFile, Auth: wrong})
	if err != nil {
		t.Fatal(err)
	}
	outside := gitRepo(t, jigd.ImportRepoDir(elsewhere, imp))
	if _, err := cw.GitImport(importing, "traido", outside, "main", false); !asErr(err, &je) || je.Code != "Forbidden" ||
		!strings.Contains(string(je.Details), "import_root") {
		t.Fatalf("git_import de fuera de las raíces declaradas: %v", err)
	}
	made1, err := c.GitImport(jigd.WithRequestID(importing, "e2e-importar"), "traido", clone, "main", false)
	if err != nil {
		t.Fatalf("git_import por red con host_only (pide jig v300): %v", err)
	}
	// Repetido con el mismo id, jig contesta lo mismo: así se demuestra qué escribió una importación.
	if again, err := c.GitImport(jigd.WithRequestID(importing, "e2e-importar"), "traido", clone, "main", false); err != nil || again.Tx != made1.Tx {
		t.Fatalf("git_import repetido: %+v %v", again, err)
	}

	// El espejo, igual: jigd lee el clon que jighub tiene en sus raíces, con un token para ese espejo activo y en una corrida.
	traido, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "traido", Name: "traido", JigdProject: "traido", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: traido.ID, UserID: &ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	mirror := uuid.New()
	if _, err := q.CreateMirror(ctx, store.CreateMirrorParams{ID: mirror, OrgID: org.ID, ProjectID: traido.ID, Url: "https://git.example/x.git",
		Branch: "main", IntervalSecs: 900, CreatedBy: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.ClaimMirror(ctx, mirror); err != nil {
		t.Fatal(err)
	}
	var theirs jigd.GitMirrorInfo
	if err := json.Unmarshal(jd.Call("git_mirror", map[string]any{"project": "traido", "sync": true}), &theirs); err != nil ||
		theirs.Path == nil || theirs.HeadCommit == nil {
		t.Fatalf("git_mirror: %+v %v", theirs, err)
	}
	work, pushed := filepath.Join(t.TempDir(), "w"), jigd.MirrorRepoDir(intake, mirror)
	if err := os.MkdirAll(pushed, 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	gitIn(intake, "clone", "-q", *theirs.Path, work)
	if err := os.WriteFile(filepath.Join(work, "b.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(work, "add", ".")
	gitIn(work, "-c", "user.name=a", "-c", "user.email=a@e", "commit", "-qm", "dos")
	gitIn(pushed, "init", "-q", "--bare") // como lo crea el espejo, con las plantillas de git
	gitIn(pushed, "fetch", "-q", work, "HEAD:refs/heads/main")
	head := gitIn(work, "rev-parse", "HEAD")
	if _, err := c.GitPush(asAna, "traido", pushed, head, *theirs.HeadCommit); !errors.As(err, &je) || !strings.Contains(string(je.Details), jigd.ReasonNoRole) {
		t.Fatalf("git_push sin espejo: %v", err)
	}
	in, err := c.GitPush(jigd.WithMirror(asAna, mirror), "traido", pushed, head, *theirs.HeadCommit)
	if err != nil || in.Commits != 1 {
		t.Fatalf("git_push por red con host_only (pide jig v300@10): %+v %v", in, err)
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

	// En duda mientras estaba cortado: nada suyo llega, lo de los demás sí.
	c.SetHeld([]string{"flujo-a"})
	defer c.SetHeld(nil)
	_, seen = follow(cursor, nil, func() []string { return []string{b, n, r} })
	for _, s := range seen {
		if strings.HasPrefix(s, "flujo-a:") {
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
