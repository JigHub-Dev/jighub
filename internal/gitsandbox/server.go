package gitsandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Server es el lado del servicio aislado: atiende una petición por proceso (systemd arranca uno por conexión).
type Server struct {
	Root     string // carpeta de las importaciones: git solo trabaja dentro
	MaxBytes int64  // tope de lo que puede ocupar la carpeta de un trabajo (0: sin tope)

	// confine encierra el hilo que lanza git: solo escribe en rw y solo lee lo del sistema. Lo cambian las pruebas.
	confine func(rw []string) error
}

// NewServerFromEnv lee la configuración del servicio. No usa la de jighub: el usuario aislado no la puede leer.
func NewServerFromEnv() (*Server, error) {
	root := os.Getenv("JIGHUB_GIT_ROOT")
	if root == "" || !filepath.IsAbs(root) {
		return nil, errors.New("falta JIGHUB_GIT_ROOT (ruta absoluta de la carpeta de las importaciones)")
	}
	s := &Server{Root: filepath.Clean(root), confine: confine}
	if v := os.Getenv("JIGHUB_GIT_MAX_MB"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("JIGHUB_GIT_MAX_MB: %q no es un número", v)
		}
		s.MaxBytes = n << 20
	}
	return s, nil
}

type frameWriter struct {
	mu   *sync.Mutex
	w    io.Writer
	kind byte
}

func (f frameWriter) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for rest := p; len(rest) > 0; {
		n := min(len(rest), maxFrame)
		if err := writeFrame(f.w, f.kind, rest[:n]); err != nil {
			return 0, err
		}
		rest = rest[n:]
	}
	return len(p), nil
}

// Serve lee una petición de conn, corre git y contesta. Cerrar la conexión mata git.
func (s *Server) Serve(ctx context.Context, conn io.ReadWriter) error {
	kind, body, err := readFrame(conn, maxRequest)
	if err != nil {
		return err
	}
	var req request
	if kind != frameRequest {
		return errors.New("petición inesperada")
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // el cliente no manda nada más: cualquier cosa, o el cierre, es cancelar
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()

	mu := &sync.Mutex{}
	stdout, stderr := frameWriter{mu, conn, frameStdout}, frameWriter{mu, conn, frameStderr}
	var res result
	if req.Probe {
		res = s.probe(stdout)
	} else {
		res = s.run(ctx, &req, stdout, stderr)
	}
	out, err := json.Marshal(res)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	return writeFrame(conn, frameExit, out)
}

// jobDir comprueba que el repositorio cae dentro de la raíz, sin enlaces que saquen de ella, y devuelve la única carpeta en la
// que git podrá escribir: la del repositorio, o la que lo contiene cuando hay que crearlo con un clon.
func (s *Server) jobDir(req *request) (string, error) {
	repo := req.Repo
	if !filepath.IsAbs(repo) || filepath.Clean(repo) != repo || !strings.HasSuffix(repo, ".git") {
		return "", fmt.Errorf("ruta de repositorio no válida: %q", repo)
	}
	dir := repo
	if req.Clone {
		dir = filepath.Dir(repo)
	}
	rel, err := filepath.Rel(s.Root, dir)
	if err != nil || !filepath.IsLocal(rel) || len(strings.Split(rel, string(filepath.Separator))) < 2 {
		return "", fmt.Errorf("%q no es la carpeta de un trabajo dentro de %q", repo, s.Root)
	}
	root, err := filepath.EvalSymlinks(s.Root)
	if err != nil {
		return "", err
	}
	// Se crea aquí y no en jighub para que sea de este usuario y del grupo de la carpeta.
	if req.Clone || len(req.Args) > 0 && req.Args[0] == "init" {
		if err := os.MkdirAll(dir, 0o775); err != nil {
			return "", err
		}
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if resolved != filepath.Join(root, rel) {
		return "", fmt.Errorf("%q no puede pasar por un enlace simbólico", repo)
	}
	return resolved, nil
}

func (s *Server) run(ctx context.Context, req *request, stdout, stderr io.Writer) result {
	fail := func(err error) result { return result{Code: -1, Error: "git aislado: " + err.Error()} }
	dir, err := s.jobDir(req)
	if err != nil {
		return fail(err)
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return fail(err)
	}
	tmp, err := os.MkdirTemp("", "trabajo-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return fail(err)
	}

	// Solo pasan las variables de git y de idioma; el resto del entorno lo pone el servicio.
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + tmp, "TMPDIR=" + tmp}
	known := ""
	replace := strings.NewReplacer()
	if f := req.SSH; f != nil {
		key, pinned := filepath.Join(tmp, "llave"), filepath.Join(tmp, "publicadas")
		known = filepath.Join(tmp, "known_hosts")
		for path, b := range map[string][]byte{key: f.Key, pinned: f.Pinned, known: f.Known} {
			if err := os.WriteFile(path, b, 0o600); err != nil {
				return fail(err)
			}
		}
		// El orden importa: known_hosts es el principio del nombre de las publicadas.
		replace = strings.NewReplacer(f.KeyPath, key, f.PinnedPath, pinned, f.KnownPath, known)
	}
	for _, kv := range req.Env {
		if strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "LC_") {
			env = append(env, replace.Replace(kv))
		}
	}
	// Ningún hook, y el repositorio puede ser de otro usuario: los clones de antes los hizo jighub.
	args := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "safe.directory=" + req.Repo}, hardArgs...)
	if req.Clone {
		args = append(args, req.Args...)
	} else {
		args = append(append(args, "-C", req.Repo), req.Args...)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if req.Analyze { // el propio binario, encerrado igual, lee la salida de git dentro de los topes de la unidad
		if bin, err = os.Executable(); err != nil {
			return fail(err)
		}
		args = append([]string{"git-analizar", req.Repo}, req.Args...)
		env = append(env, "GOMEMLIMIT=300MiB", "GOMAXPROCS=2")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, bytes.NewReader(req.Stdin), stdout, stderr
	// En su propio grupo: al cancelar caen también ssh, index-pack y lo que haya lanzado.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	if err := s.confine([]string{dir, tmp}); err != nil {
		return fail(err)
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	var tooBig bool
	done := make(chan struct{})
	var guard sync.WaitGroup
	if s.MaxBytes > 0 {
		guard.Add(1)
		go func() {
			defer guard.Done()
			t := time.NewTicker(2 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					if size(dir) > s.MaxBytes {
						tooBig = true
						cancel()
						return
					}
				}
			}
		}()
	}
	err = cmd.Wait()
	close(done)
	guard.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)

	var res result
	var exit *exec.ExitError
	switch {
	case tooBig:
		res = fail(fmt.Errorf("el repositorio pasa el tope de %d MB", s.MaxBytes>>20))
	case errors.As(err, &exit) && exit.ExitCode() < 0 && ctx.Err() == nil: // lo mató una señal que no mandamos
		res = fail(errors.New("git se detuvo por pasar un límite del servidor (memoria, tamaño de archivo o tiempo)"))
	case errors.As(err, &exit):
		res.Code = exit.ExitCode()
	case err != nil:
		res = fail(err)
	}
	// Solo si sigue siendo un fichero corriente (git podría haber puesto una tubería) y sin pasar de lo que cabe en la respuesta.
	if fi, err := os.Lstat(known); err == nil && fi.Mode().IsRegular() {
		if f, err := os.Open(known); err == nil {
			res.Known, _ = io.ReadAll(io.LimitReader(f, 256<<10))
			_ = f.Close()
		}
	}
	return res
}

func size(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
