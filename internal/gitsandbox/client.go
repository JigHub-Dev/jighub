// Package gitsandbox es el único sitio desde el que jighub lanza git. El contenido que git toca es ajeno (un servidor remoto, un
// repositorio que subió cualquiera), así que en la nube no corre con el usuario de jighub: se le pide por un socket Unix a un
// servicio aparte (`jighub git-runner`, activado por systemd) que corre como otro usuario, sin la base, sin /etc/jighub, con
// límites propios y encerrado en la carpeta de ese trabajo (docs/DESPLIEGUE.md, «git en un usuario aislado»).
//
// Hay tres modos, que decide Configure: aislado (hay socket), directo (instalación de una empresa sin socket) y cerrado (nube sin
// socket: git no corre).
package gitsandbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrUnavailable es lo que devuelve git en una instalación en la nube sin el usuario aislado.
var ErrUnavailable = errors.New("esta instalación no tiene preparado el usuario aislado para git (JIGHUB_GIT_SOCKET)")

type config struct {
	socket  string
	refused bool
}

var current atomic.Pointer[config]

// Configure fija cómo se lanza git en este proceso. socket es el del servicio aislado; required (modo nube) prohíbe correr git
// sin él.
func Configure(socket string, required bool) {
	current.Store(&config{socket: socket, refused: socket == "" && required})
}

func settings() config {
	if c := current.Load(); c != nil {
		return *c
	}
	return config{}
}

// Ready dice si git se puede lanzar.
func Ready() bool { return !settings().refused }

// Isolated dice si git corre en el usuario aislado. Las carpetas donde escribe git las crea entonces él, no jighub.
func Isolated() bool { return settings().socket != "" }

// Variables con las que quien prepara ssh dice qué archivos necesita: el usuario aislado no lee las carpetas de jighub, así que
// viajan con la petición.
const (
	envSSHKey    = "JIGHUB_SSH_KEY"
	envSSHPinned = "JIGHUB_SSH_PINNED"
	envSSHKnown  = "JIGHUB_SSH_KNOWN"
	envSSHHost   = "JIGHUB_SSH_HOST"
)

// SSHVars son las variables que acompañan a un GIT_SSH_COMMAND: la llave, las claves de host publicadas, el known_hosts que ssh
// puede ampliar y el nombre con el que anota la máquina.
func SSHVars(key, pinned, known, alias string) []string {
	return []string{envSSHKey + "=" + key, envSSHPinned + "=" + pinned, envSSHKnown + "=" + known, envSSHHost + "=" + alias}
}

// Cmd es una orden de git por lanzar. Se usa como exec.Cmd.
type Cmd struct {
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	ctx     context.Context
	repo    string
	clone   bool
	analyze bool
	args    []string

	pipes   []*io.PipeWriter
	readers []*io.PipeReader
	done    chan struct{}
	err     error
}

// Command es `git -C repo args…`.
func Command(ctx context.Context, repo string, args ...string) *Cmd {
	return &Cmd{ctx: ctx, repo: repo, args: args}
}

// Clone es `git args…` cuando lo que hace es crear repo (un clon): args ya lo nombra como destino.
func Clone(ctx context.Context, repo string, args ...string) *Cmd {
	return &Cmd{ctx: ctx, repo: repo, args: args, clone: true}
}

// Analyze pide al servicio aislado que mida repo en su misma unidad (`jighub git-analizar repo args…`): así la memoria, el
// tiempo y el procesador de quien lee la salida de git también tienen el tope del sistema. Solo con Isolated.
func Analyze(ctx context.Context, repo string, args ...string) *Cmd {
	return &Cmd{ctx: ctx, repo: repo, args: args, analyze: true}
}

// TrustRepo es para ese proceso, de un solo uso: su git abre el repositorio aunque lo haya creado otro usuario.
func TrustRepo(repo string) { hardArgs = append(hardArgs, "-c", "safe.directory="+repo) }

func (c *Cmd) argv() []string {
	if c.clone {
		return c.args
	}
	return append([]string{"-C", c.repo}, c.args...)
}

// StdoutPipe y StderrPipe se piden antes de Start.
func (c *Cmd) StdoutPipe() (io.ReadCloser, error) {
	r, w := io.Pipe()
	c.Stdout, c.pipes, c.readers = w, append(c.pipes, w), append(c.readers, r)
	return r, nil
}

func (c *Cmd) StderrPipe() (io.ReadCloser, error) {
	r, w := io.Pipe()
	c.Stderr, c.pipes, c.readers = w, append(c.pipes, w), append(c.readers, r)
	return r, nil
}

func (c *Cmd) closePipes() {
	for _, p := range c.pipes {
		_ = p.Close()
	}
}

// Start lanza git.
func (c *Cmd) Start() error {
	cfg := settings()
	var err error
	switch {
	case cfg.refused:
		err = ErrUnavailable
	case cfg.socket != "":
		err = c.startRemote(cfg.socket)
	default:
		err = c.startLocal()
	}
	if err != nil {
		c.closePipes()
	}
	return err
}

// Wait espera a que git termine. Se llama después de leer las tuberías: cierra su lado de lectura, así que no depende de que
// quien las pidió las haya vaciado (lo que quede se pierde y git no se queda escribiendo a nadie).
func (c *Cmd) Wait() error {
	if c.done == nil {
		return errors.New("git no se ha lanzado")
	}
	for _, r := range c.readers {
		_ = r.Close()
	}
	<-c.done
	return c.err
}

// Run es Start y Wait. Sin tuberías.
func (c *Cmd) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}

// Output es Run devolviendo la salida estándar, hasta maxOutput: si git escribe más, se le corta y devuelve ErrTooMuch.
func (c *Cmd) Output() ([]byte, error) {
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	c.ctx = ctx
	out := &capped{max: maxOutput, over: cancel}
	c.Stdout = out
	err := c.Run()
	if out.full {
		return nil, ErrTooMuch
	}
	return out.b.Bytes(), err
}

func (c *Cmd) startLocal() error {
	if c.analyze {
		return errors.New("medir aparte necesita el servicio aislado")
	}
	cmd := exec.CommandContext(c.ctx, "git", append(slices.Clone(hardArgs), c.argv()...)...)
	// En su propio grupo: al cancelar caen también ssh, index-pack y lo que haya lanzado.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	env, _ := splitSSH(c.Env)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, c.Stdin, c.Stdout, c.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	c.done = make(chan struct{})
	go func() {
		defer close(c.done)
		defer c.closePipes()
		c.err = cmd.Wait()
	}()
	return nil
}

// splitSSH separa las variables de SSHVars del resto del entorno.
func splitSSH(env []string) (rest []string, ssh map[string]string) {
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case envSSHKey, envSSHPinned, envSSHKnown, envSSHHost:
			if ssh == nil {
				ssh = map[string]string{}
			}
			ssh[k] = v
		default:
			rest = append(rest, kv)
		}
	}
	return rest, ssh
}

func (c *Cmd) request() (*request, error) {
	env, ssh := splitSSH(c.Env)
	req := &request{Repo: c.repo, Clone: c.clone, Analyze: c.analyze, Args: c.args, Env: env}
	if c.Stdin != nil {
		b, err := io.ReadAll(io.LimitReader(c.Stdin, maxRequest/2))
		if err != nil {
			return nil, err
		}
		req.Stdin = b
	}
	if ssh != nil {
		f := &sshFiles{KeyPath: ssh[envSSHKey], PinnedPath: ssh[envSSHPinned], KnownPath: ssh[envSSHKnown]}
		var err error
		if f.Key, err = os.ReadFile(f.KeyPath); err != nil {
			return nil, err
		}
		if f.Pinned, err = os.ReadFile(f.PinnedPath); err != nil {
			return nil, err
		}
		if f.Known, err = os.ReadFile(f.KnownPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		f.Known = knownFor(ssh[envSSHHost], f.Known)
		req.SSH = f
	}
	return req, nil
}

func (c *Cmd) startRemote(socket string) error {
	req, err := c.request()
	if err != nil {
		return err
	}
	var d net.Dialer
	conn, err := d.DialContext(c.ctx, "unix", socket)
	if err != nil {
		return fmt.Errorf("no se pudo hablar con el servicio de git aislado: %w", err)
	}
	// Cerrar la escritura es cómo se cancela: el servicio mata git al verlo y contesta, así que Wait vuelve con git ya muerto.
	stop := context.AfterFunc(c.ctx, func() {
		if u, ok := conn.(*net.UnixConn); ok && u.CloseWrite() == nil {
			time.AfterFunc(10*time.Second, func() { _ = conn.Close() })
			return
		}
		_ = conn.Close()
	})
	body, err := json.Marshal(req)
	if err == nil {
		err = writeFrame(conn, frameRequest, body)
	}
	if err != nil {
		stop()
		_ = conn.Close()
		return fmt.Errorf("no se pudo hablar con el servicio de git aislado: %w", err)
	}
	hostAlias := ""
	if _, ssh := splitSSH(c.Env); ssh != nil {
		hostAlias = ssh[envSSHHost]
	}
	c.done = make(chan struct{})
	go func() {
		defer close(c.done)
		defer c.closePipes()
		defer conn.Close()
		defer stop()
		res, err := c.receive(conn)
		switch {
		case c.ctx.Err() != nil:
			c.err = c.ctx.Err()
		case err != nil:
			// Sin respuesta final: systemd detuvo el servicio (memoria, tiempo) o no admitió otra conexión.
			const msg = "el proceso aislado de git se detuvo antes de terminar (memoria, tiempo o demasiados a la vez)"
			if c.Stderr != nil {
				_, _ = io.WriteString(c.Stderr, "fatal: "+msg+"\n")
			}
			c.err = errors.New(msg)
		default:
			if req.SSH != nil {
				if err := mergeKnownHosts(req.SSH.KnownPath, req.SSH.PinnedPath, hostAlias, res.Known); err != nil && c.Stderr != nil {
					_, _ = fmt.Fprintf(c.Stderr, "aviso: no se pudo guardar la clave del servidor: %v\n", err)
				}
			}
			switch {
			case res.Error != "":
				if c.Stderr != nil {
					_, _ = io.WriteString(c.Stderr, "fatal: "+res.Error+"\n")
				}
				c.err = errors.New(res.Error)
			case res.Code != 0:
				c.err = fmt.Errorf("exit status %d", res.Code)
			}
			if c.clone || slices.Contains(c.args, "fetch") {
				// Lo que acaba de llegar de fuera, haya terminado bien o no, lo leerán jighub y jigd: no puede apuntar a otra carpeta.
				if bad := CheckRepo(c.repo); bad != nil && !(c.err != nil && errors.Is(bad, fs.ErrNotExist)) {
					c.err = bad
				}
			}
		}
	}()
	return nil
}

// receive reparte la salida hasta el resultado final.
func (c *Cmd) receive(r io.Reader) (result, error) {
	var res result
	for {
		kind, body, err := readFrame(r, maxFrame)
		if err != nil {
			return res, err
		}
		var w io.Writer
		switch kind {
		case frameStdout:
			w = c.Stdout
		case frameStderr:
			w = c.Stderr
		case frameExit:
			return res, json.Unmarshal(body, &res)
		}
		if w != nil {
			// Si quien leía se fue, se sigue hasta el resultado sin escribirle.
			_, _ = w.Write(body)
		}
	}
}

// mergeKnownHosts anota la clave que ssh vio la primera vez en una máquina. Solo acepta líneas de la máquina a la que se conectó y
// solo si aún no se conocía: lo que venga del usuario aislado no puede cambiar la de nadie más.
func mergeKnownHosts(known, pinned, alias string, seen []byte) error {
	if alias == "" || len(seen) == 0 || len(seen) > 1<<20 {
		return nil
	}
	for _, path := range []string{known, pinned} {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if f := strings.Fields(line); len(f) > 0 && f[0] == alias {
				return nil
			}
		}
	}
	var add strings.Builder
	for _, line := range strings.Split(string(seen), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[0] != alias || !(strings.HasPrefix(f[1], "ssh-") || strings.HasPrefix(f[1], "ecdsa-")) {
			continue
		}
		if _, err := base64.StdEncoding.DecodeString(f[2]); err != nil {
			continue
		}
		add.WriteString(strings.Join(f, " ") + "\n")
	}
	if add.Len() == 0 {
		return nil
	}
	f, err := os.OpenFile(known, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(add.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
