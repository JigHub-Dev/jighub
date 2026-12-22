// Package jigdtest arranca un `jigd` de usar y tirar para las pruebas: hogar y carpetas de trabajo temporales, proyectos de prueba
// y apagado al terminar. Nunca toca ~/.jig ni el jigd de uso.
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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		t.Skip("sin binario jigd (JIGHUB_E2E_JIGD o ~/.jig/bin/jigd)")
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
		t.Skip("sin la CLI jig (JIGHUB_E2E_JIG o `jig` junto a jigd)")
	}
	return p
}

type options struct {
	delegates []string
	config    string
	args      []string
}

// Option ajusta el arranque.
type Option func(*options)

// Delegates fija quién tiene `act_as` por el socket (autoría delegada). Sin esta opción es el usuario del sistema que corre la
// prueba, que es como se instala jighub junto a jigd; sin argumentos nadie lo tiene.
func Delegates(users ...string) Option { return func(o *options) { o.delegates = users } }

// Config añade TOML al `jigd.toml` del hogar de prueba, que solo admite `[net]`, `[auth]`, `[delegates]` y `[public]`. Lo demás
// (`[trunks]`, `[verify]`, `[[approval.zones]]`) va en el `jig.toml` del proyecto.
func Config(toml string) Option { return func(o *options) { o.config += toml + "\n" } }

// Args añade argumentos a la línea de `jigd`.
func Args(args ...string) Option { return func(o *options) { o.args = append(o.args, args...) } }

// Server es un jigd de prueba en marcha.
type Server struct {
	Home   string // hogar de jigd (también HOME y JIG_HOME de la CLI)
	Work   string // carpetas de trabajo de jig
	Socket string // <Home>/jigd.sock
	Bin    string // el binario de jigd
	User   string // usuario del sistema: por el socket jigd lo ve como `local:<usuario>`

	t   testing.TB
	seq atomic.Uint64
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
	s := &Server{Home: home, Work: filepath.Join(home, "work"), Socket: filepath.Join(home, "jigd.sock"), Bin: bin, User: me, t: t}

	conf := ""
	if len(o.delegates) > 0 {
		q := make([]string, len(o.delegates))
		for i, d := range o.delegates {
			q[i] = fmt.Sprintf("%q", d)
		}
		conf = "[delegates]\nallow = [" + strings.Join(q, ", ") + "]\n"
	}
	if err := os.WriteFile(filepath.Join(home, "jigd.toml"), []byte(conf+o.config), 0o600); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(home, "jigd.log")
	logf, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, append([]string{"--home", home, "--work", s.Work}, o.args...)...)
	// JIG_DIE_WITH_PID: si la prueba muere sin limpiar, el jigd de prueba se cierra solo.
	cmd.Env = append(s.env(), fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid()))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatalf("arrancando %s: %v", bin, err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
		logf.Close()
		if t.Failed() {
			t.Logf("registro de jigd:\n%s", s.Log())
		}
	})

	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := s.Request("ping", nil); err == nil {
			return s
		} else if time.Now().After(deadline) {
			t.Fatalf("jigd no contesta: %v\n%s", err, s.Log())
		}
		select {
		case <-exited:
			t.Fatalf("jigd se cerró al arrancar:\n%s", s.Log())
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

// Request envía una operación por el socket y devuelve `result` tal cual lo da jigd (sirve para mirar su forma real).
func (s *Server) Request(op string, args map[string]any) (json.RawMessage, error) {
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
	s.Import(name, files)
	return name
}

// Import crea el proyecto `name` en @1 con esos archivos (ruta → contenido).
func (s *Server) Import(name string, files map[string]string) {
	s.t.Helper()
	src := filepath.Join(s.Home, "src-"+name)
	Write(s.t, src, files)
	s.Call("import", map[string]any{"project": name, "dir": src})
}

// Write escribe los archivos (ruta relativa → contenido) bajo dir: sirve para la carpeta que devuelve `start`.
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

// Land hace el ciclo completo de un cambio como lo haría un agente: `start` (en `trunk`; "" es principal), escribe los archivos,
// `land` y `release`. Devuelve su @N. Sirve para preparar la historia de una prueba.
func (s *Server) Land(project, trunk, motive string, files map[string]string) uint64 {
	s.t.Helper()
	const agent = "jigdtest"
	args := map[string]any{"project": project, "task": motive, "agent": agent}
	if trunk != "" {
		args["trunk"] = trunk
	}
	var started struct {
		Folder string `json:"folder"`
		Path   string `json:"path"`
	}
	s.decode(s.Call("start", args), &started)
	Write(s.t, started.Path, files)
	var landed struct {
		Landed bool   `json:"landed"`
		Tx     uint64 `json:"tx"`
	}
	raw := s.Call("land", map[string]any{"folder": started.Folder, "agent": agent, "motive": motive})
	s.decode(raw, &landed)
	s.Call("release", map[string]any{"folder": started.Folder, "agent": agent})
	if !landed.Landed {
		s.t.Fatalf("land de %q no entró: %s", motive, raw)
	}
	return landed.Tx
}

func (s *Server) decode(raw json.RawMessage, out any) {
	s.t.Helper()
	if err := json.Unmarshal(raw, out); err != nil {
		s.t.Fatalf("%v: %s", err, raw)
	}
}

// Run ejecuta la CLI de jig (CLI(t)) contra este jigd, en dir ("" es el hogar) y devuelve su salida combinada.
func (s *Server) Run(cli, dir, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Dir = dir
	if dir == "" {
		cmd.Dir = s.Home
	}
	cmd.Env = append(s.env(), "JIG_AGENT=e2e-agente")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("jig %v: tiempo agotado", args)
	}
	return out.String(), err
}
