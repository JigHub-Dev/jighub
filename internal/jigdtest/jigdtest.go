// Package jigdtest arranca un `jigd` de usar y tirar para las pruebas: hogar temporal, proyectos de prueba y apagado al terminar.
// Nunca toca ~/.jig ni el jigd de uso. Se usa como el servidor de jighub: arranca con `[server] host_only = true` (no tiene carpetas
// de trabajo en uso ni ejecuta nada) y solo se le piden operaciones del servidor (internal/jigdops). Lo que haya que ejecutar lo
// corre un runner de verdad (Runner y StartRunner).
//
// El binario es JIGHUB_E2E_JIGD o, sin esa variable, ~/.jig/bin/jigd. La prueba se salta solo si no hay binario; con binario,
// cualquier fallo al arrancar la hace fallar.
//
//	jd := jigdtest.Start(t)
//	project := jd.NewProject(map[string]string{"README.md": "# demo\n"})
//	c := jigd.New(jd.Socket)
package jigdtest

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"jighub/internal/jigdops"
)

// maxSocketPath es el tope de la ruta de un socket Unix (104 en macOS, 108 en Linux).
const maxSocketPath = 100

// Binary es la ruta del jigd con que se prueba. Sin ninguno instalado la prueba se salta.
func Binary(t testing.TB) string {
	t.Helper()
	if b := os.Getenv("JIGHUB_E2E_JIGD"); b != "" {
		if _, err := os.Stat(b); err != nil {
			t.Fatalf("JIGHUB_E2E_JIGD: %v", err)
		}
		return b
	}
	home, _ := os.UserHomeDir()
	b := filepath.Join(home, ".jig", "bin", "jigd")
	if _, err := os.Stat(b); err != nil {
		t.Skip("sin binario jigd (JIGHUB_E2E_JIGD o ~/.jig/bin/jigd)") // idioma: no: ayuda de las pruebas
	}
	return b
}

// CLI es la ruta de la CLI `jig` que acompaña a ese jigd (JIGHUB_E2E_JIG o `jig` en su misma carpeta). Sin ella la prueba se salta.
func CLI(t testing.TB) string {
	t.Helper()
	if p := os.Getenv("JIGHUB_E2E_JIG"); p != "" {
		return p
	}
	p := filepath.Join(filepath.Dir(Binary(t)), "jig")
	if _, err := os.Stat(p); err != nil {
		t.Skip("sin la CLI jig (JIGHUB_E2E_JIG o `jig` junto a jigd)") // idioma: no: ayuda de las pruebas
	}
	return p
}

type options struct {
	delegates []string
	config    string
	args      []string
	runner    bool
	env       []string
}

// Option ajusta el arranque.
type Option func(*options)

// Delegates fija quién tiene `act_as` por el socket (autoría delegada). Sin esta opción es el usuario del sistema que corre la
// prueba, que es como se instala jighub junto a jigd; sin argumentos nadie lo tiene.
func Delegates(users ...string) Option { return func(o *options) { o.delegates = users } }

// Config añade TOML al `jigd.toml` del hogar de prueba, que aquí solo admite `[net]`, `[auth]`, `[intake]` y `[public]`
// (`[server]` y `[delegates]` ya los pone Start). Lo demás (`[trunks]`, `[verify]`, `[[approval.zones]]`) va en el `jig.toml` del
// proyecto.
func Config(toml string) Option { return func(o *options) { o.config += toml + "\n" } }

// Args añade argumentos a la línea de `jigd`.
func Args(args ...string) Option { return func(o *options) { o.args = append(o.args, args...) } }

// Env añade variables de entorno al proceso, también al reiniciarlo.
func Env(vars ...string) Option { return func(o *options) { o.env = append(o.env, vars...) } }

// Server es un jigd de prueba en marcha.
type Server struct {
	Home   string // hogar de jigd (también HOME y JIG_HOME de la CLI)
	Socket string // <Home>/jigd.sock
	Bin    string // el binario de jigd
	User   string // usuario del sistema: por el socket jigd lo ve como `local:<usuario>`

	t      testing.TB
	seq    atomic.Uint64
	runner *runnerAccess // cómo entra el runner de prueba (Runner)
	args   []string      // lo añadido a la línea de jigd (Args)
	extra  []string      // lo añadido a su entorno (Env)
	cmd    *exec.Cmd
	exited chan struct{} // se cierra cuando acaba el proceso en marcha
}

// Start arranca el jigd de prueba y lo apaga (y borra sus temporales) al terminar la prueba.
func Start(t testing.TB, opts ...Option) *Server {
	t.Helper()
	bin := Binary(t)
	me := ""
	if u, err := user.Current(); err == nil {
		me = u.Username
	}
	o := options{delegates: []string{me}}
	for _, f := range opts {
		f(&o)
	}
	home := tempHome(t)
	s := &Server{Home: home, Socket: filepath.Join(home, "jigd.sock"), Bin: bin, User: me, t: t, args: o.args, extra: o.env}

	conf := "[server]\nhost_only = true\n"
	if len(o.delegates) > 0 {
		q := make([]string, len(o.delegates))
		for i, d := range o.delegates {
			q[i] = fmt.Sprintf("%q", d)
		}
		conf += "[delegates]\nallow = [" + strings.Join(q, ", ") + "]\n"
	}
	if o.runner {
		var net string
		s.runner, net = newRunnerAccess(t, home)
		conf += net
	}
	if err := os.WriteFile(filepath.Join(home, "jigd.toml"), []byte(conf+o.config), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if s.cmd != nil {
			s.Stop(os.Kill)
		}
		if t.Failed() {
			t.Logf("registro de jigd:\n%s", s.Log()) // idioma: no: ayuda de las pruebas
		}
	})
	s.Restart()
	return s
}

// Stop manda la señal y espera a que el proceso acabe: os.Kill es una caída; SIGTERM, la parada ordenada de una actualización.
func (s *Server) Stop(sig os.Signal) {
	_ = s.cmd.Process.Signal(sig)
	<-s.exited
}

// Restart arranca jigd sobre el mismo hogar y espera a que conteste. Después de Stop.
func (s *Server) Restart() {
	t := s.t
	t.Helper()
	logf, err := os.OpenFile(filepath.Join(s.Home, "jigd.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close() // el proceso tiene su copia
	cmd := exec.Command(s.Bin, append([]string{"--home", s.Home, "--work", filepath.Join(s.Home, "work")}, s.args...)...)
	// JIG_DIE_WITH_PID: si la prueba muere sin limpiar, el jigd de prueba se cierra solo.
	cmd.Env = append(append(s.env(), s.extra...), fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid()))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatalf("arrancando %s: %v", s.Bin, err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	s.cmd, s.exited = cmd, exited

	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := s.Request("ping", nil); err == nil {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("jigd no contesta: %v\n%s", err, s.Log()) // idioma: no: ayuda de las pruebas
		}
		select {
		case <-exited:
			t.Fatalf("jigd se cerró al arrancar:\n%s", s.Log()) // idioma: no: ayuda de las pruebas
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// tempHome crea el hogar temporal en una ruta corta: la del socket Unix tiene tope.
func tempHome(t testing.TB) string {
	t.Helper()
	home, err := os.MkdirTemp("", "jhjd")
	if err == nil && len(filepath.Join(home, "jigd.sock")) > maxSocketPath {
		os.RemoveAll(home)
		home, err = os.MkdirTemp("/tmp", "jhjd")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	return home
}

func (s *Server) env() []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.Home, "JIG_HOME=" + s.Home, "JIG_SEARCH=off"}
}

// Log es la salida de jigd hasta ahora.
func (s *Server) Log() string {
	b, _ := os.ReadFile(filepath.Join(s.Home, "jigd.log"))
	return string(b)
}

// Request envía una operación por el socket y devuelve `result` tal cual lo da jigd (sirve para mirar su forma real). Las que no
// son del servidor de jighub no salen.
func (s *Server) Request(op string, args map[string]any) (json.RawMessage, error) {
	if !jigdops.Allowed(op) {
		return nil, fmt.Errorf("jigdtest: «%s» no es una operación del servidor de jighub", op) // idioma: no: ayuda de las pruebas
	}
	if args == nil {
		args = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", s.Socket)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	dl, _ := ctx.Deadline()
	_ = conn.SetDeadline(dl)
	line, err := json.Marshal(map[string]any{"id": fmt.Sprintf("jigdtest-%d", s.seq.Add(1)), "op": op, "args": args})
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	raw, err := bufio.NewReaderSize(conn, 64<<10).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, fmt.Errorf("jigd %s: %s", op, resp.Error)
	}
	return resp.Result, nil
}

// Call es Request que hace fallar la prueba si jigd responde con un error.
func (s *Server) Call(op string, args map[string]any) json.RawMessage {
	s.t.Helper()
	out, err := s.Request(op, args)
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

var projects atomic.Uint64

// NewProject crea un proyecto de usar y tirar con esos archivos y devuelve su nombre.
func (s *Server) NewProject(files map[string]string) string {
	s.t.Helper()
	name := fmt.Sprintf("prueba-%d", projects.Add(1))
	s.Create(name, files)
	return name
}

// Create crea el proyecto `name` en @1 con esos archivos (ruta → contenido). Todos tienen que ser fuentes: jig rechaza el
// proyecto entero si alguno quedaría fuera. Los que no caben en una petición entran con `git_import` desde un repositorio de paso.
func (s *Server) Create(name string, files map[string]string) {
	s.t.Helper()
	list := wire(files)
	size, err := json.Marshal(list)
	if err != nil {
		s.t.Fatal(err)
	}
	if len(size) <= maxInline {
		s.Call("project_create", map[string]any{"project": name, "files": list, "agent": "jigdtest"})
		return
	}
	s.createFromGit(name, files)
}

// maxInline son los archivos que caben en una petición de 4 MiB, con sitio para el resto.
const maxInline = 4<<20 - 64<<10

func (s *Server) createFromGit(name string, files map[string]string) {
	s.t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		s.t.Skip("sin git") // idioma: no: ayuda de las pruebas
	}
	dir := filepath.Join(s.Home, "origen-"+name)
	Write(s.t, dir, files)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-f", "."}, {"-c", "user.name=jigdtest", "-c", "user.email=jigdtest@example.test", "commit", "-qm", "proyecto creado"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.Home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		if out, err := cmd.CombinedOutput(); err != nil {
			s.t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	var imported struct {
		ExcludedCount int `json:"excluded_count"`
	}
	raw := s.Call("git_import", map[string]any{"project": name, "repo": dir, "history": false})
	if s.decode(raw, &imported); imported.ExcludedCount != 0 {
		s.t.Fatalf("jig dejó archivos fuera: %s", raw) // idioma: no: ayuda de las pruebas
	}
}

// wire son los archivos como los lleva una petición.
func wire(files map[string]string) []map[string]any {
	out := []map[string]any{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		f := map[string]any{"path": path}
		if body := files[path]; utf8.ValidString(body) {
			f["content"] = body
		} else {
			f["content_base64"] = base64.StdEncoding.EncodeToString([]byte(body))
		}
		out = append(out, f)
	}
	return out
}

// Write escribe los archivos (ruta relativa → contenido) bajo dir: para preparar un repositorio de git de origen.
func Write(t testing.TB, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Land entra los archivos en `trunk` ("" es principal) con `land`, sin carpeta, y devuelve su @N. Sirve para preparar la historia
// de una prueba.
func (s *Server) Land(project, trunk, motive string, files map[string]string) uint64 {
	s.t.Helper()
	args := map[string]any{"project": project, "files": wire(files), "motive": motive, "task": motive, "agent": "jigdtest"}
	if trunk != "" {
		args["trunk"] = trunk
	}
	var landed struct {
		Landed bool   `json:"landed"`
		Tx     uint64 `json:"tx"`
	}
	raw := s.Call("land", args)
	s.decode(raw, &landed)
	if !landed.Landed {
		s.t.Fatalf("land de %q no entró: %s", motive, raw) // idioma: no: ayuda de las pruebas
	}
	return landed.Tx
}

// Delete entra un cambio de `principal` que borra esos archivos y devuelve su @N.
func (s *Server) Delete(project, motive string, paths ...string) uint64 {
	s.t.Helper()
	files := []map[string]any{}
	for _, p := range paths {
		files = append(files, map[string]any{"path": p, "delete": true})
	}
	var landed struct {
		Tx uint64 `json:"tx"`
	}
	s.decode(s.Call("land", map[string]any{"project": project, "files": files, "motive": motive, "task": motive, "agent": "jigdtest"}), &landed)
	return landed.Tx
}

func (s *Server) decode(raw json.RawMessage, out any) {
	s.t.Helper()
	if err := json.Unmarshal(raw, out); err != nil {
		s.t.Fatalf("%v: %s", err, raw)
	}
}
