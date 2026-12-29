package web_test

// Al cambiar lo que una cuenta puede en un proyecto, deja de valer allí en menos de 2 s, para la persona y para su agente, y lo que
// tienen en marcha en otro proyecto termina sin volver a entrar. Con jigd, `jig login` y jig de verdad.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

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
	"jighub/internal/timbre"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

const (
	subidaArchivos = 40
	subidaTamano   = 1 << 20
	subidaFreno    = 5 << 20 // bytes por segundo hacia jigd mientras hay una subida grande
)

// freno es un paso TCP hacia jigd que cuenta lo que sube y, si se le pide, lo hace despacio.
type freno struct {
	subido atomic.Int64
	ritmo  atomic.Int64 // bytes por segundo; 0 sin freno
}

func (f *freno) sirve(ln net.Listener, destino string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s, err := net.Dial("tcp", destino)
		if err != nil {
			c.Close()
			continue
		}
		go func() { _, _ = io.Copy(c, s); c.Close(); s.Close() }()
		go func() {
			defer c.Close()
			defer s.Close()
			buf := make([]byte, 32<<10)
			for {
				n, err := c.Read(buf)
				if n > 0 {
					if r := f.ritmo.Load(); r > 0 {
						time.Sleep(time.Duration(int64(n)) * time.Second / time.Duration(r))
					}
					if _, werr := s.Write(buf[:n]); werr != nil {
						return
					}
					f.subido.Add(int64(n))
				}
				if err != nil {
					return
				}
			}
		}()
	}
}

type mundoDeAcceso struct {
	t                             *testing.T
	ctx                           context.Context
	e                             *env
	cuentas                       *accounts.Service
	cli, public, addr, base, cert string
	log                           func() string
	freno                         *freno
	org                           store.Organization
	ana, paco, bot                store.User
	priv, otro                    store.Project
	http                          *http.Client
	rawPaco                       string
	jd                            *jigdtest.Server
}

func nuevoMundoDeAcceso(t *testing.T, vacios ...string) *mundoDeAcceso {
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
	pemBytes, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pemBytes)
	ts := httptest.NewUnstartedServer(nil)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	base := "https://" + ts.Listener.Addr().String()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dentro := ln.Addr().String()
	ln.Close()
	paso, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { paso.Close() })
	f := &freno{}
	go f.sirve(paso, dentro)
	addr := paso.Addr().String()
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
dpop = "optional"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, dentro, cert, key, public, base, public, "file://"+jwks)))
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := tls.Dial("tcp", dentro, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jigd no escucha: %v\n%s", err, jd.Log())
		}
	}
	jd.Create("priv", map[string]string{"README.md": "# priv\n"})
	jd.Create("otro", map[string]string{"README.md": "# otro\n"})
	for _, v := range vacios { // como los que jighub crea para subir una historia que ya existe
		jd.Create(v, map[string]string{})
	}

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
	bell := timbre.Nuevo(pool) // como en cmd/jighub: el corte sale al apuntarse, sin esperar la ronda
	go bell.Run(ctx)
	srv.SetTimbre(bell)
	go srv.RunCuts(ctx)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.sql(t, `INSERT INTO instance_settings (key, value) VALUES ('ritmo:web', '100000'), ('ritmo:token', '100000'), ('ritmo:account', '100000')`)
	ts.Config.Handler = e.h
	ts.StartTLS()
	t.Cleanup(ts.Close)
	m := &mundoDeAcceso{t: t, ctx: ctx, e: e, cuentas: accounts.New(pool, authz.New(q)), cli: cli, public: public, addr: addr,
		base: base, cert: cert, log: jd.Log, jd: jd, freno: f,
		http: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}}

	alta := func(handle, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, $2 FROM organizations WHERE slug = 'equipo'`, u.ID, role)
		return u
	}
	m.ana, m.paco = alta("ana", "owner"), alta("paco", "contributor")
	if m.org, err = q.GetOrgBySlug(ctx, "equipo"); err != nil {
		t.Fatal(err)
	}
	proyecto := func(slug string) store.Project {
		var p store.Project
		if err := pool.QueryRow(ctx, `SELECT id FROM projects WHERE slug = $1`, slug).Scan(&p.ID); err != nil {
			t.Fatal(err)
		}
		full, err := q.GetProjectByID(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return full
	}
	m.priv, m.otro = proyecto("priv"), proyecto("otro")
	if m.bot, err = m.cuentas.CreateAgent(ctx, accounts.Caller{Actor: authz.ActorOf(m.paco)}, accounts.AgentInput{Handle: "paco-bot"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{m.priv, m.otro} {
		m.rol(p, "paco", authz.RoleContributor)
		m.rol(p, "paco-bot", authz.RoleContributor)
	}
	for _, v := range vacios {
		m.rol(proyecto(v), "paco", authz.RoleContributor)
	}
	raw, _, err := tokens.New(pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(m.paco)},
		tokens.CreateInput{Owner: m.paco, Name: "de paco", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	m.rawPaco = raw
	return m
}

func (m *mundoDeAcceso) caller() accounts.Caller { return accounts.Caller{Actor: authz.ActorOf(m.ana)} }

func (m *mundoDeAcceso) rol(p store.Project, handle string, r authz.Role) {
	m.t.Helper()
	if err := m.cuentas.SetProjectUserRole(m.ctx, m.caller(), p, handle, r); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mundoDeAcceso) quitaRol(p store.Project, u uuid.UUID) {
	m.t.Helper()
	var id uuid.UUID
	if err := m.e.pl.QueryRow(m.ctx, `SELECT id FROM project_roles WHERE project_id = $1 AND user_id = $2`, p.ID, u).Scan(&id); err != nil {
		m.t.Fatal(err)
	}
	if err := m.cuentas.RemoveProjectRole(m.ctx, m.caller(), p, id); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mundoDeAcceso) cortesMandados() {
	m.t.Helper()
	(&agenteConJig{t: m.t, ctx: m.ctx, e: m.e, log: m.log}).cortesMandados()
}

// firmado canjea la ficha larga de paco por un token para jigd, como un guion sin `jig login`.
func (m *mundoDeAcceso) firmado() string { return m.canje(m.rawPaco) }

// canje cambia un token largo por el de minutos para jigd.
func (m *mundoDeAcceso) canje(largo string) string {
	m.t.Helper()
	cj := &canje{e: m.e, t: m.t}
	code, out := cj.token(url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "subject_token": {largo}, "audience": {m.public}})
	tok, _ := out["access_token"].(string)
	if code != 200 || tok == "" {
		m.t.Fatalf("canje: %d %v", code, out)
	}
	return tok
}

func (m *mundoDeAcceso) lee(token, p string) (bool, string) {
	b, _ := json.Marshal(map[string]any{"id": "1", "op": "trunk_records", "args": map[string]any{"project": p, "from": 1}})
	r, _ := http.NewRequest(http.MethodPost, m.public+"/v1/trunk_records", bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	resp, err := m.http.Do(r)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var o struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(body, &o)
	return o.OK, fmt.Sprintf("%d %.200s", resp.StatusCode, body)
}

// maquina es una carpeta HOME con su `jig login` y una carpeta de trabajo en cada proyecto.
type maqDeAcceso struct {
	m       *mundoDeAcceso
	nombre  string
	home    string
	carpeta map[string]string
	n       int
	ficha   string // archivo de JIG_TOKEN_FILE; vacío: con `jig login`
}

func (q *maqDeAcceso) vars() []string {
	v := []string{"HOME=" + q.home, "PATH=" + filepath.Dir(q.m.cli) + ":" + os.Getenv("PATH"), "JIG_CA_FILE=" + q.m.cert,
		"SSL_CERT_FILE=" + q.m.cert, "JIG_AGENT=" + q.nombre, "JIG_SEARCH=off", "BROWSER=true", fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid())}
	if q.ficha != "" {
		v = append(v, "JIG_TOKEN_FILE="+q.ficha)
	}
	return v
}

func (q *maqDeAcceso) jig(dir string, args ...string) (string, error) {
	c, cancel := context.WithTimeout(q.m.ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, q.m.cli, args...)
	if dir == "" {
		dir = q.home
	}
	cmd.Dir, cmd.Env = dir, q.vars()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// maquinaNueva hace `jig login` (aprobado por paco, para sí o para su agente), clona y abre una carpeta en cada proyecto.
func (m *mundoDeAcceso) maquinaNueva(nombre string, como string) *maqDeAcceso {
	t := m.t
	t.Helper()
	home, err := os.MkdirTemp("", "jhc") // corto: debajo va el socket de jigd
	if err != nil {
		t.Fatal(err)
	}
	q := &maqDeAcceso{m: m, nombre: nombre, home: home, carpeta: map[string]string{}}
	t.Cleanup(func() {
		_ = exec.Command("pkill", "-f", "--", "--home "+home).Run()
		_ = os.RemoveAll(home)
	})
	login := exec.CommandContext(m.ctx, m.cli, "login", m.public)
	login.Dir, login.Env = home, q.vars()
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
		t.Fatalf("jig login no dio código: %s\n%s", out.String(), m.log())
	}
	m.e.sessionFor(t, m.paco.ID)
	form := url.Values{"user_code": {code}, "como": {como}, "permiso": {"project.read", "project.land"}, "alcance": {"todo"}}
	r := httptest.NewRequest(http.MethodPost, m.base+"/dispositivo/aprobar", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", m.base)
	r.AddCookie(m.e.cookie)
	w := httptest.NewRecorder()
	m.e.h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("aprobar: %d %.1500s", w.Code, w.Body.String())
	}
	if err := login.Wait(); err != nil {
		t.Fatalf("jig login: %v %s", err, out.String())
	}
	q.abre()
	return q
}

// abre clona y abre una carpeta en cada proyecto, y entra un primer cambio.
func (q *maqDeAcceso) abre() {
	m, nombre, t := q.m, q.nombre, q.m.t
	t.Helper()
	for _, p := range []string{"priv", "otro"} {
		if o, err := q.jig("", "clone", m.public+"/"+p); err != nil {
			t.Fatalf("clone %s: %v %s\n%s", p, err, o, m.log())
		}
		o, err := q.jig("", "--server", m.public, "--project", p, "start", "tarea de "+nombre+" en "+p)
		if err != nil {
			t.Fatalf("start %s: %v %s\n%s", p, err, o, m.log())
		}
		for _, l := range strings.Split(o, "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "/") {
				if st, err := os.Stat(l); err == nil && st.IsDir() {
					q.carpeta[p] = l
					break
				}
			}
		}
		if q.carpeta[p] == "" {
			t.Fatalf("sin carpeta: %s", o)
		}
		if o, err := q.entra(p); err != nil {
			t.Fatalf("primer land %s: %v %s\n%s", p, err, o, m.log())
		}
	}
}

// entra es un `jig land` pequeño en el proyecto p.
func (q *maqDeAcceso) entra(p string) (string, error) {
	q.m.t.Helper()
	q.n++
	why := fmt.Sprintf("cambio %d de %s", q.n, q.nombre)
	if err := os.WriteFile(filepath.Join(q.carpeta[p], fmt.Sprintf("%s-%d.txt", q.nombre, q.n)), []byte(why+"\n"), 0o644); err != nil {
		q.m.t.Fatal(err)
	}
	return q.jig(q.carpeta[p], "land", why)
}

type finDeSubida struct {
	out    string
	err    error
	motivo string
	desde  time.Time
	hasta  time.Time
}

// sube empieza un `jig land` grande en «otro».
func (q *maqDeAcceso) sube() <-chan finDeSubida {
	t := q.m.t
	t.Helper()
	q.n++
	motivo := fmt.Sprintf("subida grande %d de %s", q.n, q.nombre)
	peso := make([]byte, subidaTamano)
	for i := range subidaArchivos {
		_, _ = rand.Read(peso)
		if err := os.WriteFile(filepath.Join(q.carpeta["otro"], fmt.Sprintf("%s-peso-%02d.bin", q.nombre, i)), peso, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fin := make(chan finDeSubida, 1)
	go func() {
		desde := time.Now()
		out, err := q.jig(q.carpeta["otro"], "land", motivo)
		fin <- finDeSubida{out, err, motivo, desde, time.Now()}
	}()
	return fin
}

// niega mide cuánto tarda jigd en negar p a un token ya firmado.
func (m *mundoDeAcceso) niega(paso, token, p string, t0 time.Time) {
	m.t.Helper()
	for {
		ok, why := m.lee(token, p)
		if !ok {
			m.t.Logf("TABLA %s | token ya firmado negado en %s a los %.2f s | %.80s", paso, p, time.Since(t0).Seconds(), why)
			break
		}
		if time.Since(t0) > 5*time.Second {
			m.t.Errorf("%s: %s sigue valiendo", paso, p)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if d := time.Since(t0); d > 2*time.Second {
		m.t.Errorf("%s: tardó %v en negarse %s", paso, d, p)
	}
}

// devuelve da otra vez a paco y a su agente el rol en priv: quitar el de la persona se lleva también el del agente.
func (m *mundoDeAcceso) devuelve() {
	m.t.Helper()
	m.rol(m.priv, "paco", authz.RoleContributor)
	m.rol(m.priv, "paco-bot", authz.RoleContributor)
}

// caso lanza las subidas en «otro», hace el cambio a medias y mide.
func (m *mundoDeAcceso) caso(paso string, a float64, cambio func(), maquinas ...*maqDeAcceso) {
	t := m.t
	t.Helper()
	// jig no pide otro token porque al suyo le falte un permiso: lo de casos anteriores se descarta para partir de lo que hay hoy.
	m.e.sql(t, `INSERT INTO jigd_cortes (sub) VALUES ('paco'), ('paco-bot')`)
	m.cortesMandados()
	alEmpezarUnSegundo() // los cortes van por segundos enteros: desde el siguiente, lo que se firme ya no le alcanza
	for _, q := range maquinas {
		if out, err := q.entra("priv"); err != nil {
			t.Fatalf("%s: control: %s no entra en priv antes del cambio: %v %.600s", paso, q.nombre, err, out)
		}
	}
	firmado := m.firmado()
	if ok, why := m.lee(firmado, "priv"); !ok {
		t.Fatalf("%s: control: %s", paso, why)
	}
	m.freno.ritmo.Store(subidaFreno)
	defer m.freno.ritmo.Store(0)
	antes := m.freno.subido.Load()
	var fines []<-chan finDeSubida
	for _, q := range maquinas {
		fines = append(fines, q.sube())
	}
	objetivo := antes + int64(a*float64(len(maquinas)*subidaArchivos*subidaTamano))
	for deadline := time.Now().Add(90 * time.Second); m.freno.subido.Load() < objetivo; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s: la subida no avanza: %d de %d", paso, m.freno.subido.Load()-antes, objetivo-antes)
		}
	}
	t0 := time.Now()
	cambio()
	hecho := time.Now()
	if maquinas[0].nombre == "paco-mac" {
		m.niega(paso, firmado, "priv", hecho)
	} else if ok, why := m.lee(firmado, "priv"); !ok { // el cambio es solo del agente
		t.Errorf("%s: cortó a la persona: %.300s", paso, why)
	}
	var negadas sync.WaitGroup
	for _, q := range maquinas {
		negadas.Add(1)
		go func() {
			defer negadas.Done()
			out, err := q.entra("priv")
			d := time.Since(hecho)
			if err == nil {
				t.Errorf("%s: %s aún entra cambios en priv a los %v: %.300s", paso, q.nombre, d, out)
			}
			t.Logf("TABLA %s | %s: jig land en priv negado a los %.2f s | %.160q", paso, q.nombre, d.Seconds(), out)
			if d > 2*time.Second {
				t.Errorf("%s: %s: la negativa tardó %v", paso, q.nombre, d)
			}
		}()
	}
	negadas.Wait()
	// El token sacado sin `jig login` no se renueva solo: se dice qué pasa en «otro».
	ok, why := m.lee(firmado, "otro")
	t.Logf("TABLA %s | token sin jig login, en otro tras el cambio: vale=%v | %.100s", paso, ok, why)
	for i, q := range maquinas {
		f := <-fines[i]
		s := fmt.Sprintf("duró %.2f s, cambio a los %.2f s, terminó %.2f s después", f.hasta.Sub(f.desde).Seconds(), t0.Sub(f.desde).Seconds(), f.hasta.Sub(hecho).Seconds())
		t.Logf("TABLA %s | %s: subida en otro (%.0f%% enviado): %s, error=%v", paso, q.nombre, a*100, s, f.err)
		if f.err != nil {
			t.Errorf("%s: %s: la subida en otro proyecto falló: %v %.900s", paso, q.nombre, f.err, f.out)
		}
		if f.hasta.Before(t0) {
			t.Errorf("%s: %s: la subida acabó antes del cambio: no prueba nada", paso, q.nombre)
		}
		m.freno.ritmo.Store(0)
		desde := time.Now()
		out, err := q.entra("otro")
		t.Logf("TABLA %s | %s: la siguiente en otro: %.2f s, error=%v", paso, q.nombre, time.Since(desde).Seconds(), err)
		if err != nil {
			t.Errorf("%s: %s: la siguiente subida falló: %v %.600s", paso, q.nombre, err, out)
		}
		log, err := q.jig("", "--server", m.public, "log", "--project", "otro")
		if n := strings.Count(log, f.motivo+" "); err != nil || (f.err == nil && n != 1) {
			t.Errorf("%s: %s: la subida grande está %d veces en el tronco (%v)\n%.900s", paso, q.nombre, n, err, log)
		}
	}
}

// Pide JIGHUB_E2E_JIGD y JIGHUB_E2E_JIG. Tarda más de un minuto: cinco cambios, cada uno con subidas de 40 MB frenadas para que
// el cambio caiga a mitad.
func TestRealAccesoPorProyectoEnJigd(t *testing.T) {
	m := nuevoMundoDeAcceso(t)
	version, _ := exec.Command(m.cli, "--version").CombinedOutput()
	t.Logf("jig: %s", strings.TrimSpace(string(version)))
	persona := m.maquinaNueva("paco-mac", "")
	agente := m.maquinaNueva("paco-bot", m.bot.ID.String())

	m.caso("quitar del proyecto", 0.3, func() { m.quitaRol(m.priv, m.paco.ID) }, persona, agente)
	m.devuelve()

	m.caso("de escribir a leer", 0.6, func() { m.rol(m.priv, "paco", authz.RoleReader) }, persona, agente)
	// Sigue leyendo, sin volver a entrar.
	for _, q := range []*maqDeAcceso{persona, agente} {
		if out, err := q.jig("", "--server", m.public, "log", "--project", "priv"); err != nil {
			t.Errorf("de escribir a leer: %s ya no lee: %v %.600s", q.nombre, err, out)
		}
	}

	team, err := m.cuentas.CreateTeam(m.ctx, m.caller(), m.org, "nucleo", "Núcleo", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.cuentas.AddTeamMember(m.ctx, m.caller(), m.org, team.ID, "paco"); err != nil {
		t.Fatal(err)
	}
	if err := m.cuentas.SetProjectTeamRole(m.ctx, m.caller(), m.priv, team.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	m.quitaRol(m.priv, m.paco.ID)
	m.rol(m.priv, "paco-bot", authz.RoleContributor) // paco sigue entrando por el equipo
	m.caso("salir del equipo", 0.1, func() {
		if err := m.cuentas.RemoveTeamMember(m.ctx, m.caller(), m.org, team.ID, m.paco.ID); err != nil {
			t.Fatal(err)
		}
	}, persona, agente)
	m.devuelve()

	m.caso("quitar el rol propio del agente", 0.8, func() { m.quitaRol(m.priv, m.bot.ID) }, agente)
	// La persona conserva lo suyo.
	if out, err := persona.entra("priv"); err != nil {
		t.Errorf("quitar el rol del agente cortó a la persona: %v %.600s", err, out)
	}
}

// Un cambio pedido justo después de la baja (el mismo segundo del corte) entra en otro proyecto sin volver a entrar.
// Tarda más de 5 s: dos `jig login` y seis vueltas, cada una desde el segundo siguiente.
func TestRealCambioJustoTrasElCorte(t *testing.T) {
	m := nuevoMundoDeAcceso(t)
	persona := m.maquinaNueva("paco-mac", "")
	agente := m.maquinaNueva("paco-bot", m.bot.ID.String())
	bien, mal := 0, 0
	for i := range 6 {
		m.cortesMandados()
		alEmpezarUnSegundo()
		for _, q := range []*maqDeAcceso{persona, agente} {
			if out, err := q.entra("otro"); err != nil {
				t.Fatalf("control %d %s: %v %.600s\n%s", i, q.nombre, err, out, m.log())
			}
		}
		if i%2 == 0 {
			m.quitaRol(m.priv, m.paco.ID)
		} else {
			m.rol(m.priv, "paco", authz.RoleReader)
		}
		hecho := time.Now()
		for _, q := range []*maqDeAcceso{persona, agente} {
			out, err := q.entra("otro")
			if err != nil {
				mal++
				t.Errorf("vuelta %d: %s, a los %.2f s de la baja: %v %.400s", i, q.nombre, time.Since(hecho).Seconds(), err, out)
			} else {
				bien++
			}
		}
		m.rol(m.priv, "paco", authz.RoleContributor)
	}
	t.Logf("TABLA justo tras el corte | entraron %d, fallaron %d", bien, mal)
}

// Sin `jig login` (un guion o un CI con un token largo): el de minutos se vuelve a pedir con el mismo token largo, y con eso sigue
// en los demás proyectos sin que la persona haga nada. Tarda unos 5 s: tres carpetas con jig de verdad.
func TestRealSinJigLoginTrasElCambio(t *testing.T) {
	m := nuevoMundoDeAcceso(t)
	largo := func(owner store.User, proyectos ...uuid.UUID) string {
		raw, _, err := tokens.New(m.e.pl, authz.New(m.e.q)).Create(m.ctx, accounts.Caller{Actor: authz.ActorOf(m.paco)},
			tokens.CreateInput{Owner: owner, Name: "de ci " + uuid.NewString(), Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand}, ProjectIDs: proyectos})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	casos := []struct{ nombre, largo string }{
		{"paco-ci", largo(m.paco)},
		{"paco-lista", largo(m.paco, m.priv.ID, m.otro.ID)},
		{"paco-bot", largo(m.bot)},
	}
	maquinas := make([]*maqDeAcceso, len(casos))
	pide := func(i int) {
		t.Helper()
		if err := os.WriteFile(maquinas[i].ficha, []byte(m.canje(casos[i].largo)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range casos {
		home, err := os.MkdirTemp("", "jhc")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = exec.Command("pkill", "-f", "--", "--home "+home).Run()
			_ = os.RemoveAll(home)
		})
		maquinas[i] = &maqDeAcceso{m: m, nombre: c.nombre, home: home, carpeta: map[string]string{}, ficha: filepath.Join(home, "ficha")}
		pide(i)
		maquinas[i].abre()
	}
	m.cortesMandados()
	alEmpezarUnSegundo()
	for i, q := range maquinas {
		pide(i)
		var claims struct{ Iat, Exp int64 }
		tok, _ := os.ReadFile(q.ficha)
		parte, _ := base64.RawURLEncoding.DecodeString(strings.Split(string(tok), ".")[1])
		_ = json.Unmarshal(parte, &claims)
		t.Logf("DATO sin login | %s: el token para jigd vale %d s", q.nombre, claims.Exp-claims.Iat)
		if out, err := q.entra("otro"); err != nil {
			t.Fatalf("control %s: %v %.600s", q.nombre, err, out)
		}
	}
	m.quitaRol(m.priv, m.paco.ID)
	hecho := time.Now()
	m.cortesMandados()
	enSeguida := m.canje(casos[0].largo)
	ok, why := m.lee(enSeguida, "otro")
	t.Logf("DATO sin login | canje pedido a los %.2f s del cambio: vale=%v %.90s", time.Since(hecho).Seconds(), ok, why)
	for _, q := range maquinas {
		out, err := q.entra("otro")
		t.Logf("TABLA sin login | %s: con el token de antes, en otro: entra=%v | %.200q", q.nombre, err == nil, out)
	}
	alEmpezarUnSegundo()
	for i, q := range maquinas {
		pide(i)
		out, err := q.entra("otro")
		t.Logf("TABLA sin login | %s: canjeado otra vez, en otro a los %.2f s del cambio: entra=%v", q.nombre, time.Since(hecho).Seconds(), err == nil)
		if err != nil {
			t.Errorf("%s: con el mismo token largo no vuelve a entrar en otro proyecto: %v %.600s", q.nombre, err, out)
		}
		if out, err := q.entra("priv"); err == nil {
			t.Errorf("%s: sigue entrando en priv: %.300s", q.nombre, out)
		}
	}
}

// cambios cuenta lo que hay en el tronco de p según jigd.
func (m *mundoDeAcceso) cambios(p string) int {
	m.t.Helper()
	alEmpezarUnSegundo()
	b, _ := json.Marshal(map[string]any{"id": "1", "op": "trunk_records", "args": map[string]any{"project": p, "from": 1}})
	r, _ := http.NewRequest(http.MethodPost, m.public+"/v1/trunk_records", bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+m.canje(m.rawPaco))
	resp, err := m.http.Do(r)
	if err != nil {
		m.t.Fatal(err)
	}
	defer resp.Body.Close()
	var o struct {
		OK     bool
		Result struct{ Data []byte }
	}
	if err := json.NewDecoder(resp.Body).Decode(&o); err != nil || !o.OK {
		m.t.Fatalf("leer %s: %d %v", p, resp.StatusCode, err)
	}
	return bytes.Count(o.Result.Data, []byte("\n"))
}

func pesados(t *testing.T, dir, prefijo string, n int) {
	t.Helper()
	peso := make([]byte, subidaTamano)
	for i := range n {
		_, _ = rand.Read(peso)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%02d.bin", prefijo, i)), peso, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// `jig push` y `jig git upload` en marcha mientras se corta la cuenta por un cambio en otro proyecto: la subida termina entera o
// no deja nada, y repetida entra. Tarda más de dos minutos: seis subidas de 38 MB frenadas para que los cambios caigan a mitad.
func TestRealSubirHistoriaConUnCambio(t *testing.T) {
	const porCambio, cambios = 12, 3
	m := nuevoMundoDeAcceso(t, "subida-1", "subida-2", "subida-3", "desde-git-1", "desde-git-2", "desde-git-3")
	q := m.maquinaNueva("paco-mac", "")
	orden := func(dir, name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(m.ctx, name, args...)
		cmd.Dir, cmd.Env = dir, append(q.vars(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v %s", name, args, err, out)
		}
	}
	carpeta := func(n string) string {
		d := filepath.Join(q.home, n)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	// El proyecto de jig que se sube con `jig push`.
	origen := carpeta("origen")
	pesados(t, origen, "uno", 1)
	orden(origen, m.cli, "init", "--project", "origen")
	for c := range cambios {
		out, err := q.jig("", "--project", "origen", "start", fmt.Sprintf("tanda %d", c))
		if err != nil {
			t.Fatalf("start: %v %s", err, out)
		}
		var w string
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "/") {
				if st, err := os.Stat(l); err == nil && st.IsDir() {
					w = l
					break
				}
			}
		}
		pesados(t, w, fmt.Sprintf("tanda%d", c), porCambio)
		if out, err := q.jig(w, "land", fmt.Sprintf("tanda %d", c)); err != nil {
			t.Fatalf("land local: %v %s", err, out)
		}
		orden(w, m.cli, "release")
	}
	// El repositorio de git que se sube con `jig git upload`.
	repo := carpeta("repo")
	orden(repo, "git", "init", "-q", "-b", "main")
	for c := range cambios {
		pesados(t, repo, fmt.Sprintf("tanda%d", c), porCambio)
		orden(repo, "git", "add", "-A")
		orden(repo, "git", "-c", "user.name=paco", "-c", "user.email=paco@ejemplo.test", "commit", "-q", "-m", fmt.Sprintf("tanda %d", c))
	}
	push := func(destino string) (string, error) {
		out, err := q.jig(origen, "--json", "push", m.public, destino, "--dry-run")
		var r struct {
			Result struct {
				ID string `json:"report_id"`
			}
		}
		if i := strings.Index(out, "{"); err != nil || i < 0 || json.NewDecoder(strings.NewReader(out[i:])).Decode(&r) != nil || r.Result.ID == "" {
			return out, fmt.Errorf("ensayo: %v", err)
		}
		return q.jig(origen, "push", m.public, destino, "--confirm", r.Result.ID)
	}
	git := func(destino string) (string, error) {
		return q.jig("", "--server", m.public, "git", "upload", repo, "--project", destino)
	}
	total := int64(porCambio * cambios * subidaTamano)
	entero := map[string]int{}
	for _, caso := range []struct {
		tipo, destino string
		sube          func(string) (string, error)
		en            []float64 // cuándo se corta, en partes de lo que hay que subir
	}{
		{"jig push", "subida-1", push, []float64{0.4}},
		{"jig git upload", "desde-git-1", git, []float64{0.4}},
		{"jig push", "subida-2", push, []float64{0.25, 0.65}},
		{"jig git upload", "desde-git-2", git, []float64{0.25, 0.65}},
		// Un cambio tras otro mientras dure la subida: más de lo que jig repite solo.
		{"jig push", "subida-3", push, []float64{0.1, 0.25, 0.4, 0.55, 0.7, 0.85, 1, 1.15, 1.3, 1.45, 1.6, 1.75}},
		{"jig git upload", "desde-git-3", git, []float64{0.1, 0.25, 0.4, 0.55, 0.7, 0.85, 1, 1.15, 1.3, 1.45, 1.6, 1.75}},
	} {
		m.devuelve()
		m.cortesMandados()
		habia := m.cambios(caso.destino)
		m.freno.ritmo.Store(subidaFreno)
		desde := m.freno.subido.Load()
		fin := make(chan finDeSubida, 1)
		go func() {
			t0 := time.Now()
			out, err := caso.sube(caso.destino)
			fin <- finDeSubida{out: out, err: err, desde: t0, hasta: time.Now()}
		}()
		var f *finDeSubida
		cortes := 0
		for i, parte := range caso.en {
			for f == nil && m.freno.subido.Load()-desde < int64(parte*float64(total)) {
				select {
				case x := <-fin:
					f = &x
				case <-time.After(20 * time.Millisecond):
				}
			}
			if f != nil {
				break
			}
			if i > 0 {
				m.devuelve()
			}
			m.quitaRol(m.priv, m.paco.ID)
			m.cortesMandados()
			cortes++
		}
		if f == nil {
			x := <-fin
			f = &x
		}
		m.freno.ritmo.Store(0)
		mandado := m.freno.subido.Load() - desde
		hay := m.cambios(caso.destino)
		t.Logf("TABLA %s | cortes en marcha: %d | terminó=%v en %.1f s | cambios en el destino %d -> %d | mandado %.0f de %.0f MB | %.300q",
			caso.tipo, cortes, f.err == nil, f.hasta.Sub(f.desde).Seconds(), habia, hay, float64(mandado)/1e6, float64(total)/1e6, f.out)
		if cortes < min(len(caso.en), 2) {
			t.Errorf("%s: la subida acabó antes de los cortes: %d de %d", caso.tipo, cortes, len(caso.en))
		}
		if f.err != nil {
			if hay != habia {
				t.Errorf("%s: falló y dejó algo: %d -> %d", caso.tipo, habia, hay)
			}
			alEmpezarUnSegundo()
			out, err := caso.sube(caso.destino)
			hay = m.cambios(caso.destino)
			t.Logf("TABLA %s | repetida: entra=%v | cambios en el destino %d | %.200q", caso.tipo, err == nil, hay, out)
			if err != nil {
				t.Errorf("%s: repetida no entra: %v %.900s", caso.tipo, err, out)
				continue
			}
		}
		if hay < cambios {
			t.Errorf("%s: quedó a medias: %d cambios en el destino", caso.tipo, hay)
		}
		if antes, ok := entero[caso.tipo]; ok && antes != hay {
			t.Errorf("%s: con distintos cortes quedan distintos cambios: %d y %d", caso.tipo, antes, hay)
		}
		entero[caso.tipo] = hay
	}
	// `jig git import` haría un proyecto nuevo, y esos solo se crean en jighub: se niega sin dejar nada.
	for i, args := range [][]string{{"--history", repo}, {repo}} {
		n := fmt.Sprintf("nuevo-%d", i)
		out, err := q.jig("", append(append([]string{"--server", m.public, "git", "import"}, args...), "--project", n)...)
		alEmpezarUnSegundo()
		_, falta := m.jd.Request("trunk_records", map[string]any{"project": n, "from": 1})
		if err == nil || falta == nil {
			t.Errorf("jig git import %s: se esperaba que se negara sin crear nada: entra=%v, existe=%v %.600s", n, err == nil, falta == nil, out)
		}
	}
}
