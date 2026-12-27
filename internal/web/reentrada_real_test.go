package web_test

// El mismo recorrido con jig y jigd de verdad: un agente hace `jig login` otra vez en su máquina y sigue trabajando.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

type salidaDeLogin struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *salidaDeLogin) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *salidaDeLogin) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type agenteConJig struct {
	t           *testing.T
	ctx         context.Context
	e           *env
	cli, public string
	addr, base  string
	cert        string
	log         func() string
	quitarRol   func()
	bot         store.User
	paco        store.User
}

// maquinaDeAgente es una carpeta HOME con su `jig`: su clave, su sesión y su carpeta de trabajo.
type maquinaDeAgente struct {
	a             *agenteConJig
	home, carpeta string
}

func nuevoAgenteConJig(t *testing.T) *agenteConJig {
	t.Helper()
	jigdtest.Binary(t)
	cli := jigdtest.CLI(t)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	pool := dbtest.Pool(t)
	q := store.New(pool)
	datos := t.TempDir()
	master, err := secretbox.LoadMasterKey("", datos)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	jwks := filepath.Join(dir, "jwks.json")
	jb, _ := json.Marshal(keys.JWKS(ctx))
	if err := os.WriteFile(jwks, jb, 0o644); err != nil {
		t.Fatal(err)
	}
	cert, key := redCert(t, dir)
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(nil)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	base := "https://" + ts.Listener.Addr().String()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	public := "https://" + addr
	jd := jigdtest.Start(t, jigdtest.Delegates(), jigdtest.Config(fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q
public_reads = false

[auth]
approvers = "human"

[auth.issuers.jighub]
iss = %q
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, addr, cert, key, public, base, public, "file://"+jwks)))
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jigd no escucha: %v\n%s", err, jd.Log())
		}
	}
	jd.Create("priv", map[string]string{"README.md": "# priv\n"})

	issuer := &jigdauth.Issuer{Iss: base, Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	nc, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: base, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true,
		DataDir: datos, JigdPublicURL: public, JigdAudiences: []string{public}}
	srv, err := web.New(ctx, cfg, pool, nc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'private'`); err != nil {
		t.Fatal(err)
	}
	srv.SyncVisibility(ctx)
	go srv.RunCuts(ctx)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.sql(t, `INSERT INTO instance_settings (key, value) VALUES ('ritmo:web', '100000'), ('ritmo:token', '100000'), ('ritmo:account', '100000')`)
	ts.Config.Handler = e.h
	ts.StartTLS()
	t.Cleanup(ts.Close)
	cuentas := accounts.New(pool, authz.New(q))

	alta := func(handle, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, $2 FROM organizations WHERE slug = 'equipo'`, u.ID, role)
		return u
	}
	ana, paco := alta("ana", "owner"), alta("paco", "contributor")
	anaC := accounts.Caller{Actor: authz.ActorOf(ana)}
	var p store.Project
	if err := pool.QueryRow(ctx, `SELECT id FROM projects WHERE slug = 'priv'`).Scan(&p.ID); err != nil {
		t.Fatal(err)
	}
	priv, err := q.GetProjectByID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := cuentas.CreateAgent(ctx, accounts.Caller{Actor: authz.ActorOf(paco)}, accounts.AgentInput{Handle: "paco-bot"})
	if err != nil {
		t.Fatal(err)
	}
	for _, handle := range []string{"paco", "paco-bot"} {
		if err := cuentas.SetProjectUserRole(ctx, anaC, priv, handle, authz.RoleContributor); err != nil {
			t.Fatal(err)
		}
	}
	return &agenteConJig{t: t, ctx: ctx, e: e, cli: cli, public: public, addr: addr, base: base, cert: cert, log: jd.Log, bot: bot, paco: paco,
		quitarRol: func() { e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, bot.ID) }}
}

func (a *agenteConJig) maquina() *maquinaDeAgente {
	a.t.Helper()
	home, err := os.MkdirTemp("", "jhc") // corto: debajo va el socket de jigd
	if err != nil {
		a.t.Fatal(err)
	}
	m := &maquinaDeAgente{a: a, home: home}
	a.t.Cleanup(func() {
		_ = exec.Command("pkill", "-f", "--", "--home "+home).Run()
		_ = os.RemoveAll(home)
	})
	return m
}

func (m *maquinaDeAgente) vars() []string {
	return []string{"HOME=" + m.home, "PATH=" + filepath.Dir(m.a.cli) + ":" + os.Getenv("PATH"), "JIG_CA_FILE=" + m.a.cert,
		"SSL_CERT_FILE=" + m.a.cert, "JIG_AGENT=paco-bot", "JIG_SEARCH=off", "BROWSER=true", fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid())}
}

func (m *maquinaDeAgente) jig(dir string, args ...string) (string, error) {
	c, cancel := context.WithTimeout(m.a.ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, m.a.cli, args...)
	if dir == "" {
		dir = m.home
	}
	cmd.Dir, cmd.Env = dir, m.vars()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// entra es un `jig login` entero, aprobado por paco en nombre de su agente.
func (m *maquinaDeAgente) entra() {
	a, t := m.a, m.a.t
	t.Helper()
	login := exec.CommandContext(a.ctx, a.cli, "login", a.public)
	login.Dir, login.Env = m.home, m.vars()
	out := &salidaDeLogin{}
	login.Stdout, login.Stderr = out, out
	if err := login.Start(); err != nil {
		t.Fatal(err)
	}
	code, re := "", regexp.MustCompile(`\b[B-DF-HJ-NP-TV-Z]{4}-[B-DF-HJ-NP-TV-Z]{4}\b`)
	for deadline := time.Now().Add(20 * time.Second); code == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		code = re.FindString(out.String())
	}
	if code == "" {
		t.Fatalf("jig login no dio código: %s\n%s", out.String(), a.log())
	}
	a.e.sessionFor(t, a.paco.ID)
	form := url.Values{"user_code": {code}, "como": {a.bot.ID.String()}, "permiso": {"project.land"}, "alcance": {"todo"}}
	r := httptest.NewRequest(http.MethodPost, a.base+"/dispositivo/aprobar", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", a.base)
	r.AddCookie(a.e.cookie)
	w := httptest.NewRecorder()
	a.e.h.ServeHTTP(w, r)
	if w.Code != 200 {
		body, _ := io.ReadAll(w.Body)
		t.Fatalf("aprobar: %d %.1500s", w.Code, body)
	}
	if err := login.Wait(); err != nil {
		t.Fatalf("jig login: %v %s", err, out.String())
	}
}

// prepara abre la carpeta de trabajo y entra un primer cambio.
func (m *maquinaDeAgente) prepara() {
	a, t := m.a, m.a.t
	t.Helper()
	m.entra()
	out, err := m.jig("", "clone", a.public+"/priv")
	if err != nil {
		t.Fatalf("clone: %v %s\n%s", err, out, a.log())
	}
	out, err = m.jig("", "--server", a.public, "--project", "priv", "start", "tarea del agente")
	if err != nil {
		t.Fatalf("start: %v %s\n%s", err, out, a.log())
	}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "/") {
			if st, err := os.Stat(l); err == nil && st.IsDir() {
				m.carpeta = l
				break
			}
		}
	}
	if m.carpeta == "" {
		t.Fatalf("sin carpeta: %s", out)
	}
	if out, err := m.land("primero de " + filepath.Base(m.home)); err != nil {
		t.Fatalf("primer land: %v %s\n%s", err, out, a.log())
	}
}

func (m *maquinaDeAgente) escribe(name string, data []byte) {
	m.a.t.Helper()
	if err := os.WriteFile(filepath.Join(m.carpeta, name), data, 0o644); err != nil {
		m.a.t.Fatal(err)
	}
}

func (m *maquinaDeAgente) land(why string) (string, error) {
	m.a.t.Helper()
	m.escribe(strings.ReplaceAll(why, " ", "-")+".txt", []byte(why+"\n"))
	return m.jig(m.carpeta, "land", why)
}

func (m *maquinaDeAgente) leer() (string, error) {
	return m.jig("", "--server", m.a.public, "log", "--project", "priv")
}

func (m *maquinaDeAgente) tokenFile() string {
	return filepath.Join(m.home, ".jig/remotes", m.a.addr, "token")
}

// cortesMandados espera a que no quede ningún corte sin mandar.
func (a *agenteConJig) cortesMandados() {
	a.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var n int
		if err := a.e.pl.QueryRow(a.ctx, `SELECT count(*) FROM jigd_cortes WHERE hecho IS NULL`).Scan(&n); err != nil {
			a.t.Fatal(err)
		}
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("quedan %d cortes sin mandar\n%s", n, a.log())
		}
	}
}

func TestAgenteVuelveAEntrarConJig(t *testing.T) {
	a := nuevoAgenteConJig(t)
	m := a.maquina()
	m.prepara()
	anterior, err := os.ReadFile(m.tokenFile())
	if err != nil {
		t.Fatal(err)
	}

	// Vuelve a entrar con una subida en marcha. Esa subida puede caer con la sesión que se reemplaza.
	peso := make([]byte, 3<<20)
	for i := range 30 {
		_, _ = rand.Read(peso)
		m.escribe(fmt.Sprintf("peso-%02d.bin", i), peso)
	}
	subida := make(chan string, 1)
	go func() {
		out, err := m.jig(m.carpeta, "land", "subida grande")
		subida <- fmt.Sprintf("%v | %.300s", err, out)
	}()
	time.Sleep(150 * time.Millisecond)
	m.entra()
	if out, err := m.leer(); err != nil {
		t.Fatalf("leer nada más entrar: %v %s\n%s", err, out, a.log())
	}
	t.Logf("la subida que estaba en marcha: %s", <-subida)
	a.cortesMandados()
	if out, err := m.land("tras volver a entrar"); err != nil {
		t.Fatalf("land tras volver a entrar: %v %s\n%s", err, out, a.log())
	}

	// El token de la sesión anterior no vale. (Un jig que renueva al rechazo lo cambia por uno nuevo.)
	nuevo, err := os.ReadFile(m.tokenFile())
	if err != nil {
		t.Fatal(err)
	}
	// Con su jigd local parado, para que lea el token del disco.
	_ = exec.Command("pkill", "-f", "--", "--home "+m.home).Run()
	time.Sleep(time.Second)
	if err := os.WriteFile(m.tokenFile(), anterior, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := m.leer()
	quedo, _ := os.ReadFile(m.tokenFile())
	if err == nil && bytes.Equal(quedo, anterior) {
		t.Fatalf("se leyó con el token de la sesión anterior: %.300s", out)
	}
	if err := os.WriteFile(m.tokenFile(), nuevo, 0o600); err != nil {
		t.Fatal(err)
	}

	// Dos veces seguidas.
	m.entra()
	m.entra()
	desde := time.Now()
	a.cortesMandados()
	if out, err := m.land("tras entrar dos veces"); err != nil {
		t.Fatalf("land tras entrar dos veces: %v %s\n%s", err, out, a.log())
	}
	t.Logf("DATO cambio entrado a los %.1f s de volver a entrar", time.Since(desde).Seconds())

	// Quitar el acceso de verdad sigue cortando.
	a.quitarRol()
	a.cortesMandados()
	if out, err := m.land("sin rol"); err == nil {
		t.Fatalf("entró un cambio sin acceso: %s", out)
	}
}

func TestAgenteEnDosMaquinasConJig(t *testing.T) {
	a := nuevoAgenteConJig(t)
	uno, dos := a.maquina(), a.maquina()
	uno.prepara()
	dos.prepara()
	a.cortesMandados()
	if out, err := uno.land("uno con dos conectadas"); err != nil {
		t.Fatalf("entrar en otra máquina no corta: %v %s\n%s", err, out, a.log())
	}
	uno.entra()
	a.cortesMandados()
	if out, err := uno.land("uno tras volver a entrar"); err != nil {
		t.Fatalf("la que volvió a entrar: %v %s\n%s", err, out, a.log())
	}
	// jigd corta por cuenta y hora: la otra depende de que su jig renueve (al rechazo o al vencer el token).
	out, err := dos.land("dos despues")
	t.Logf("la otra máquina, justo después: %v | %.300s", err, out)
}
