package web_test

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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// redCert escribe un certificado de hoja propio para 127.0.0.1.
func redCert(t *testing.T, dir string) (certFile, keyFile string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "jigd de prueba"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage: x509.KeyUsageDigitalSignature, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for f, b := range map[string]*pem.Block{certFile: {Type: "CERTIFICATE", Bytes: der}, keyFile: {Type: "PRIVATE KEY", Bytes: kb}} {
		if err := os.WriteFile(f, pem.EncodeToMemory(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return certFile, keyFile
}

// redEnv es jighub en una máquina y jigd «en otra»: hablan solo por HTTPS con DPoP y tokens que emite jighub, validados contra su
// JWKS. ana y beto no administran la instalación ni la organización.
type redEnv struct {
	*env
	jd        *jigdtest.Server
	net       *jigd.Client
	ana, beto store.User
	cookies   map[string]*http.Cookie
	// La dirección de red de jigd, su certificado y la carpeta de datos de jighub.
	public, cert, dir string
}

// redJigd arranca un jigd que solo escucha por HTTPS y admite los tokens firmados con keySet.
func redJigd(t *testing.T, keySet any) (jd *jigdtest.Server, public, cert string) {
	t.Helper()
	dir := t.TempDir()
	jwks := filepath.Join(dir, "jwks.json")
	jb, _ := json.Marshal(keySet)
	if err := os.WriteFile(jwks, jb, 0o644); err != nil {
		t.Fatal(err)
	}
	cert, key := redCert(t, dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	public = "https://" + addr
	jd = jigdtest.Start(t, jigdtest.Delegates(), jigdtest.Config(fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q
public_reads = true

[auth]
approvers = "human"

[auth.issuers.jighub]
iss = "http://localhost:8080"
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, addr, cert, key, public, public, "file://"+jwks)))
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jigd no escucha por la red: %v\n%s", err, jd.Log())
		}
	}
	return jd, public, cert
}

func newRedEnv(t *testing.T) *redEnv {
	t.Helper()
	jigdtest.Binary(t)
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := redJigd(t, keys.JWKS(ctx))
	jd.Create("mio", map[string]string{"README.md": "# Mío\n\nuno\n", "docs/a.txt": "a\n"})
	jd.Create("ajeno", map[string]string{"README.md": "# Ajeno\n"})

	issuer := &jigdauth.Issuer{Iss: "http://localhost:8080", Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	nc, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, nc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &redEnv{env: &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}, jd: jd, net: nc, cookies: map[string]*http.Cookie{},
		public: public, cert: cert, dir: cfg.DataDir}
	// Los dos proyectos son públicos: lo ajeno se ve, así que lo que se prueba es escribir.
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		handle string
		u      *store.User
	}{{"ana", &e.ana}, {"beto", &e.beto}} {
		if *p.u, err = q.CreateUser(ctx, store.CreateUserParams{Handle: p.handle, DisplayName: p.handle}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_roles (org_id, project_id, user_id, role, created_by)
		SELECT org_id, id, $1, 'contributor', $1 FROM projects WHERE slug = 'mio'`, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	return e
}

// as cambia a la sesión de u (la abre la primera vez).
func (e *redEnv) as(t *testing.T, u store.User) {
	t.Helper()
	if c := e.cookies[u.ID.String()]; c != nil {
		e.cookie = c
		return
	}
	e.sessionFor(t, u.ID)
	e.cookies[u.ID.String()] = e.cookie
}

var redHidden = regexp.MustCompile(`<input type="hidden" name="(base|hash|ruta_orig|eol)" value="([^"]*)"`)

// open abre el editor de un archivo y devuelve el formulario que mandaría el navegador al guardar.
func (e *redEnv) open(t *testing.T, project, path, content, motive string) url.Values {
	t.Helper()
	w := e.get(t, "/equipo/"+project+"/editar/"+path)
	page := body(w)
	if w.Code != 200 {
		t.Fatalf("editor de %s/%s: %d %.600s", project, path, w.Code, page)
	}
	f := url.Values{"accion": {"guardar"}, "ruta": {path}, "contenido": {content}, "motivo": {motive}}
	for _, m := range redHidden.FindAllStringSubmatch(page, -1) {
		if f.Get(m[1]) == "" {
			f.Set(m[1], m[2])
		}
	}
	return f
}

// content es lo que de verdad hay en la punta de principal, leído por el socket.
func (e *redEnv) content(t *testing.T, project, path string) string {
	t.Helper()
	b, _, err := jigd.New(e.jd.Socket).ReadFile(context.Background(), project, 0, path, 1<<20)
	if err != nil {
		t.Fatalf("leer %s/%s: %v", project, path, err)
	}
	return string(b)
}

func (e *redEnv) log(t *testing.T, project string) string {
	t.Helper()
	return string(e.jd.Call("log", map[string]any{"project": project, "limit": 20}))
}

// Lo que una persona invitada (ni administra la instalación ni la organización) tiene que poder hacer con jigd al otro lado de la
// red: editar y guardar dos veces seguidas, chocar sin pisar, proponer, unir lo suyo y lo de otra persona y crear un tronco. Y lo
// que no: escribir en el proyecto de otros.
func TestRealPorRedUnaPersonaInvitada(t *testing.T) {
	e := newRedEnv(t)
	ctx := context.Background()
	e.as(t, e.ana)

	// Guardar, dos veces seguidas.
	for i, text := range []string{"# Mío\n\ndos\n", "# Mío\n\ntres\n"} {
		f := e.open(t, "mio", "README.md", text, fmt.Sprintf("edición %d", i+1))
		w := e.postForm(t, "/equipo/mio/editar", f)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("guardar %d: %d %.900s", i+1, w.Code, body(w))
		}
		if got := e.content(t, "mio", "README.md"); got != text {
			t.Fatalf("guardar %d dejó %q", i+1, got)
		}
	}
	if l := e.log(t, "mio"); !strings.Contains(l, `"human":"ana"`) || !strings.Contains(l, "edición 2") {
		t.Errorf("el registro no dice que lo hizo ana: %s", l)
	}

	// Choque: el archivo cambia entre abrir y guardar; no se pisa nada.
	f := e.open(t, "mio", "README.md", "# Mío\n\nde ana\n", "mi cambio")
	e.jd.Land("mio", "", "cambio de otra persona", map[string]string{"README.md": "# Mío\n\nde otra\n"})
	w := e.postForm(t, "/equipo/mio/editar", f)
	if w.Code != http.StatusConflict {
		t.Fatalf("choque: %d %.900s", w.Code, body(w))
	}
	if got := e.content(t, "mio", "README.md"); got != "# Mío\n\nde otra\n" {
		t.Fatalf("el choque pisó el archivo: %q", got)
	}

	// Proponer (beto no puede escribir en el proyecto) y que ana la una: entra con beto como autor.
	e.as(t, e.beto)
	f = e.open(t, "mio", "docs/a.txt", "a de beto\n", "propuesta de beto")
	if w = e.postForm(t, "/equipo/mio/editar", f); w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "/propuestas/1") {
		t.Fatalf("proponer: %d %q %.900s", w.Code, w.Header().Get("Location"), body(w))
	}
	if got := e.content(t, "mio", "docs/a.txt"); got != "a\n" {
		t.Fatalf("la propuesta entró en principal: %q", got)
	}
	e.postSeen(t, "/equipo/mio/propuestas/1/unir", url.Values{"version": {"1"}}) // sin permiso: redirige con un aviso
	if got := e.content(t, "mio", "docs/a.txt"); got != "a\n" {
		t.Fatalf("beto unió su propia propuesta: %q", got)
	}
	e.as(t, e.ana)
	if page := body(e.get(t, "/equipo/mio/propuestas/1")); strings.Contains(page, "solo lee") {
		t.Error("la página todavía dice que por red solo se lee")
	}
	if w = e.postSeen(t, "/equipo/mio/propuestas/1/unir", url.Values{"version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("unir la de beto: %d %.900s", w.Code, body(w))
	}
	if got := e.content(t, "mio", "docs/a.txt"); got != "a de beto\n" {
		t.Fatalf("unir no dejó el cambio: %q\n%s", got, body(e.get(t, "/equipo/mio/propuestas/1")))
	}
	if l := e.log(t, "mio"); !strings.Contains(l, `"human":"beto"`) || !strings.Contains(l, `"merged_by":"ana"`) {
		t.Errorf("la unión no conserva al autor y a quien unió: %s", l)
	}

	// Una propuesta de ana tiene tronco corto y se une injertándolo (graft, clase trunk).
	w = e.postForm(t, "/equipo/mio/propuestas", url.Values{"titulo": {"Guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md"}, "contenido": {"guía\n"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("propuesta de ana: %d %.900s", w.Code, body(w))
	}
	socket := jigd.New(e.jd.Socket)
	if w = e.postSeen(t, "/equipo/mio/propuestas/2/unir", url.Values{"version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("unir la de ana: %d %.900s", w.Code, body(w))
	}
	if got := e.content(t, "mio", "docs/guia.md"); got != "guía\n" {
		t.Fatalf("el injerto no dejó el archivo: %q", got)
	}
	// Lo suyo queda firmado por ella con el token, sin declarar autor: no hizo falta `act_as`.
	if res, err := socket.Log(ctx, "mio", 0, 0, 1); err != nil || len(res.Records) != 1 {
		t.Fatalf("log: %+v %v", res, err)
	} else if r := res.Records[0]; r.Human == nil || *r.Human != "ana" || r.MergedBy != nil ||
		r.Responsible == nil || !r.Responsible.Verified || r.Responsible.ID != "user:"+e.ana.ID.String() {
		t.Errorf("la firma de la unión propia: %s %+v", e.log(t, "mio"), r.Responsible)
	}
	if res, err := socket.Trunks(ctx, "mio"); err != nil || !slices.ContainsFunc(res.Trunks, func(i jigd.TrunkInfo) bool {
		return i.Name == "propuesta/2" && i.GraftedTo == jigd.Principal && len(i.GraftedChanges) > 0
	}) {
		t.Fatalf("la propuesta de ana no entró injertando su tronco: %+v %v", res.Trunks, err)
	}

	// Crear un tronco.
	w = e.postForm(t, "/equipo/mio/troncos", url.Values{"nombre": {"experimento"}, "proposito": {"probar cosas"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear tronco: %d %.900s", w.Code, body(w))
	}
	if res, err := socket.Trunks(ctx, "mio"); err != nil || !slices.ContainsFunc(res.Trunks, func(i jigd.TrunkInfo) bool { return i.Name == "experimento" }) {
		t.Fatalf("el tronco no está en jig: %+v %v", res, err)
	}

	// Lo ajeno: ana lo ve, pero ni el editor entra al tronco, ni crea troncos, ni el emisor le da un token para escribirlo.
	f = e.open(t, "ajeno", "README.md", "# tomado\n", "no debería")
	w = e.postForm(t, "/equipo/ajeno/editar", f)
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "/propuestas/") {
		t.Fatalf("editar lo ajeno tiene que quedar en propuesta: %d %q %.600s", w.Code, w.Header().Get("Location"), body(w))
	}
	e.postForm(t, "/equipo/ajeno/troncos", url.Values{"nombre": {"intruso"}, "proposito": {"x"}}) // sin permiso: redirige con un aviso
	if res, err := socket.Trunks(ctx, "ajeno"); err != nil || len(res.Trunks) != 1 {
		t.Fatalf("ana creó un tronco en lo ajeno: %+v %v", res.Trunks, err)
	}
	for _, u := range []store.User{e.ana, e.beto} {
		who := authz.ActorOf(u)
		signed := jigd.WithIdentity(authz.WithActor(ctx, func() authz.Actor { return who }), jigd.Identity{Handle: u.Handle})
		_, err := e.net.Land(signed, jigd.LandInput{Project: "ajeno", Base: 1, Motive: "x", Files: []jigd.LandFile{{Path: "intruso", Content: []byte("x")}}})
		var je *jigd.Error
		if !errors.As(err, &je) || je.Code != "Forbidden" {
			t.Fatalf("%s escribió (o falló por otra cosa) en el proyecto ajeno: %v", u.Handle, err)
		}
		if err := e.net.TrunkCreate(signed, "ajeno", jigd.TrunkCreateInput{Name: "intruso", Purpose: "x"}); !errors.As(err, &je) || je.Code != "Forbidden" {
			t.Fatalf("%s creó un tronco (o falló por otra cosa) en el proyecto ajeno: %v", u.Handle, err)
		}
	}
	if got := e.content(t, "ajeno", "README.md"); got != "# Ajeno\n" {
		t.Fatalf("lo ajeno cambió: %q", got)
	}
}
