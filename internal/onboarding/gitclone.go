package onboarding

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jighub/internal/gitsandbox"
	"jighub/internal/netguard"
	"jighub/internal/obs"
)

// Failure es un fallo de la importación que ya se entiende: lleva un código estable, el mensaje para la persona y si reintentar
// puede servir. Un fallo sin remedio (token malo, repositorio que no existe, nombre repetido) no se reintenta solo.
type Failure struct {
	Code      string
	Msg       string
	Permanent bool
}

func (f *Failure) Error() string { return f.Msg }

// Códigos de fallo.
const (
	CodeAuth     = "auth"      // el repositorio pide credenciales o el token no alcanza
	CodeNotFound = "no_existe" // el repositorio o la rama no existen
	CodeNetwork  = "red"       // no se pudo hablar con el servidor de git
	CodeTooBig   = "grande"    // el repositorio pasa el tope de tamaño
	CodeEmpty    = "vacio"     // no tiene confirmaciones
	CodeName     = "nombre"    // el nombre ya existe en jigd
	CodeJigd     = "jigd"      // jigd rechazó o no respondió
	CodeGit      = "git"       // otro fallo de git
	CodeQuota    = "cuota"     // el plan de la organización no admite otro proyecto
	CodeCanceled = "cancelada"
	CodeHostKey  = "clave_servidor" // la clave de host ssh no es la conocida
	CodeMoved    = "movido"         // el servidor redirige y con token no se le sigue
)

// CloneOpts son los datos de un clon.
type CloneOpts struct {
	URL    *url.URL
	Dir    string // destino: un repositorio desnudo
	Branch string // vacío: la rama por defecto del servidor
	Token  string // opcional; nunca se escribe en un archivo ni en la línea de comandos
	// SSHEnv hace que git use la llave del proyecto (Service.openSSH); solo para direcciones ssh.
	SSHEnv    []string
	AllowHTTP bool
	// AllowPrivate admite un servidor de la red interna; si no, git solo llega a direcciones públicas (netguard).
	AllowPrivate bool
	MaxBytes     int64         // 0: sin tope
	Timeout      time.Duration // 0: una hora
	Idle         time.Duration // sin datos ni avance durante este tiempo se corta; 0: idleGit
	Progress     func(pct int, detail string)
}

const cloneMarker = ".jighub-clone-ok"

// CloneDone dice si Dir ya trae un clon completo (la reanudación salta el clon).
func CloneDone(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, cloneMarker))
	return err == nil
}

// Clone trae el repositorio completo como repositorio desnudo en Dir. El token viaja solo por el entorno del proceso de git y lo
// entrega un ayudante de credenciales para esa ruta exacta (credencial.go), así que no aparece en `ps`, en `.git/config` ni en la
// dirección.
func Clone(ctx context.Context, o CloneOpts) error {
	if o.Timeout == 0 {
		o.Timeout = time.Hour
	}
	if o.Idle == 0 {
		o.Idle = idleGit
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	if err := os.RemoveAll(o.Dir); err != nil {
		return err
	}
	// 0750 y no 0700: jigd lee este clon y puede correr con otro usuario, del grupo de la carpeta (deploy/linux). Con git
	// aislado la crea él, para que pueda escribir dentro.
	if !gitsandbox.Isolated() {
		if err := os.MkdirAll(filepath.Dir(o.Dir), 0o750); err != nil {
			return err
		}
	}
	tr, err := newTransport(o.URL, o.Token, o.SSHEnv, o.AllowHTTP, o.AllowPrivate)
	if err != nil {
		return err
	}
	defer tr.close()
	args := append(tr.args, "clone", "--bare", "--progress", "--no-tags")
	if o.Branch != "" {
		args = append(args, "--single-branch", "--branch", o.Branch)
	}
	args = append(args, "--", Remote(o.URL), o.Dir)
	cmd := gitsandbox.Clone(ctx, o.Dir, args...)
	cmd.Env = tr.env
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return &Failure{Code: CodeGit, Msg: oculto("No se pudo ejecutar git en el servidor.", err)}
	}
	var tail tailBuf
	done := make(chan struct{})
	g := watch(o.Dir, o.MaxBytes, o.Idle, done, cancel)
	go func() {
		defer close(done)
		defer obs.Rescue("onboarding.progreso")
		lastPct := -1
		parseProgress(stderr, func(line string) {
			line = redact(line, o.Token)
			tail.add(line)
			pct, detail, ok := progressOf(line)
			if !ok {
				return
			}
			// Solo cuenta como avance lo que mide git aquí: lo que dice el servidor («remote: …») lo puede inventar. Mientras se
			// reciben objetos el avance tampoco vale (un goteo de objetos pequeños lo movería): ahí manda el ritmo de lo que llega.
			if pct > lastPct && !strings.HasPrefix(line, "remote:") && !strings.HasPrefix(line, "Receiving objects") && !strings.HasPrefix(line, "Unpacking objects") {
				lastPct = pct
				g.progress()
			}
			if o.Progress != nil {
				o.Progress(pct, detail)
			}
		})
	}()
	<-done
	werr := cmd.Wait()
	// El vigilante mide de tanto en tanto: lo que entró en el último tramo se mide aquí.
	over := g.tooBig.Load() || (o.MaxBytes > 0 && dirSize(o.Dir) > o.MaxBytes)
	if werr == nil && !over {
		return writeMarker(filepath.Join(o.Dir, cloneMarker))
	}
	_ = os.RemoveAll(o.Dir)
	if over {
		return &Failure{Code: CodeTooBig, Permanent: true, Msg: fmt.Sprintf("El repositorio pasa el tope de %d MB que admite esta instalación (JIGHUB_IMPORT_MAX_MB).", o.MaxBytes>>20)}
	}
	if tr.blocked() {
		return blockedFailure()
	}
	if g.stalled.Load() {
		return stalledFailure(o.Idle)
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// Permanente: reintentarlo solo volvería a ocupar la plaza otro tanto.
			return &Failure{Code: CodeNetwork, Permanent: true, Msg: "El clon tardó más de " + o.Timeout.String() + " y se detuvo. Se puede reanudar."}
		}
		return &Failure{Code: CodeCanceled, Permanent: true, Msg: "Importación cancelada."}
	}
	if f := limitFailure(tail.String()); f != nil {
		return f
	}
	if f := tr.moved(ctx, tail.String(), "git-upload-pack"); f != nil {
		return f
	}
	if o.URL.Scheme == "ssh" {
		return classifySSH(tail.String(), o.Branch, o.URL)
	}
	return classify(tail.String(), o.Branch, o.Token != "")
}

// sizeCheck es cada cuánto se mide una carpeta que git está llenando.
const sizeCheck = 500 * time.Millisecond

// idleGit es cuánto aguanta una descarga sin que llegue nada ni avance.
const idleGit = 5 * time.Minute

// idleBytes es lo que tiene que crecer la carpeta para que cuente como que empezaron a llegar datos; después, en cada plazo
// sin avance tiene que crecer al ritmo de minRate (bytes por segundo): un servidor a gotas no llega.
const (
	idleBytes = 64 << 10
	minRate   = 32 << 10
)

// gitWatch vigila una descarga de git.
type gitWatch struct {
	tooBig, stalled atomic.Bool
	moves           atomic.Int64
}

func (g *gitWatch) progress() { g.moves.Add(1) }

// watch mide cada sizeCheck la carpeta que git está llenando, hasta que se cierre done, y llama a stop si pasa de max bytes (0:
// sin tope) o si en idle (0: sin plazo) ni llegó al ritmo mínimo ni hubo avance.
func watch(dir string, max int64, idle time.Duration, done <-chan struct{}, stop func()) *gitWatch {
	g := &gitWatch{}
	if max <= 0 && idle <= 0 {
		return g
	}
	go func() {
		t := time.NewTicker(sizeCheck)
		defer t.Stop()
		var size, moves int64
		moved := time.Now()
		started := false // ya llegó algo: lo de antes (el origen preparando el paquete) no cuenta para el ritmo
		need := int64(idle.Seconds() * minRate)
		if need < idleBytes {
			need = idleBytes
		}
		for {
			select {
			case <-done:
				return
			case now := <-t.C:
				n := dirSize(dir)
				if max > 0 && n > max {
					g.tooBig.Store(true)
					stop()
					return
				}
				if m := g.moves.Load(); n >= size+need || m != moves || (!started && n >= size+idleBytes) {
					size, moves, moved, started = n, m, now, true
				} else if idle > 0 && now.Sub(moved) > idle {
					g.stalled.Store(true)
					stop()
					return
				}
			}
		}
	}()
	return g
}

func stalledFailure(idle time.Duration) *Failure {
	return &Failure{Code: CodeNetwork, Msg: "El servidor de git dejó de mandar datos (casi nada en " + idle.String() + ") y se cortó la descarga. Se puede reanudar."}
}

// limitFailure reconoce que git no pudo por el tamaño de lo que traía, porque venía mal formado o porque lo mató el sistema;
// nil si fue otra cosa. Lo que mató el sistema se reintenta (el git de importar es lo primero que cae cuando falta memoria, y
// puede haber sido por lo que pesaba otra cosa a la vez), con los intentos que conceda la cola; lo demás, no. Usa CodeGit y no
// CodeTooBig: así no se borra el clon y se puede reanudar.
func limitFailure(out string) *Failure {
	low := strings.ToLower(out)
	has := func(marks ...string) bool {
		return slices.ContainsFunc(marks, func(m string) bool { return strings.Contains(low, m) })
	}
	const tooMuch = "El repositorio necesita más memoria, disco o tiempo de los que admite este servidor, y se detuvo."
	// Primero lo que daría lo mismo otra vez: la señal 25 es SIGXFSZ (archivo demasiado grande).
	switch {
	case has("died of signal 25", "file too large", "out of memory", "mmap failed", "más de lo que jighub admite"):
		return &Failure{Code: CodeGit, Permanent: true, Msg: tooMuch}
	case has("died of signal 9", "signal: killed", "cannot allocate memory", "límite del servidor", "se detuvo antes de terminar"):
		return &Failure{Code: CodeGit, Msg: "El servidor detuvo git, por falta de memoria o por uno de sus límites. Si vuelve a pasar, el repositorio pide más de lo que admite este servidor."}
	case has("died of signal", "signal: "):
		return &Failure{Code: CodeGit, Permanent: true, Msg: tooMuch}
	}
	if strings.Contains(low, "fsck error") {
		return &Failure{Code: CodeGit, Permanent: true, Msg: "El repositorio tiene objetos mal formados (git fsck los rechaza): no se importa."}
	}
	return nil
}

// writeMarker crea la señal sin seguir lo que hubiera en esa ruta: la carpeta la escribió el usuario de git, y un enlace ahí haría
// que jighub escribiera donde él no puede.
func writeMarker(path string) error {
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString("ok\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// transport son los `-c` de git y su entorno para hablar con un origen: https por el proxy de netguard, o ssh con la llave ya puesta.
type transport struct {
	args, env    []string
	proxy        *netguard.Proxy
	u            *url.URL
	token        string // vacío: sin credencial (o por ssh)
	allowPrivate bool
}

func newTransport(u *url.URL, token string, sshEnv []string, allowHTTP, allowPrivate bool) (*transport, error) {
	t := &transport{args: []string{"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "credential.helper="}, env: gitEnv(), u: u, allowPrivate: allowPrivate}
	if u.Scheme == "ssh" {
		if len(sshEnv) == 0 {
			return nil, errors.New("falta la llave ssh")
		}
		t.args = append(t.args, "-c", "protocol.ssh.allow=always")
		t.env = append(t.env, sshEnv...)
		return t, nil
	}
	proxy, err := netguard.StartProxy(allowPrivate)
	if err != nil {
		return nil, err
	}
	t.proxy = proxy
	// lowSpeed: el propio git corta un servidor mudo o a gotas.
	t.args = append(t.args, "-c", "protocol.https.allow=always", "-c", "http.proxy="+proxy.URL, "-c", "http.lowSpeedLimit=100", "-c", "http.lowSpeedTime=180")
	if allowHTTP {
		t.args = append(t.args, "-c", "protocol.http.allow=always")
	}
	if token != "" {
		t.token = token
		t.useCredential()
	}
	return t, nil
}

func (t *transport) close() {
	if t.proxy != nil {
		t.proxy.Close()
	}
}

func (t *transport) blocked() bool { return t.proxy != nil && t.proxy.Blocked() }

// gitEnv es el entorno de git: sin configuración del sistema ni del usuario y sin preguntar nada por terminal.
func gitEnv() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "LANG=C", "LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ASKPASS=/usr/bin/true", "GIT_LFS_SKIP_SMUDGE=1",
	}
}

// redact quita el token (y su forma en base64) de un texto antes de que se guarde o se muestre.
func redact(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, token, "«token»")
	for _, user := range []string{"x-access-token", "oauth2", "x-token-auth"} {
		s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte(user+":"+token)), "«token»")
	}
	return s
}

// Redact es redact para quien guarda errores de git en otro sitio.
func Redact(s, token string) string { return redact(s, token) }

type tailBuf struct {
	mu    sync.Mutex
	lines []string
}

func (t *tailBuf) add(l string) {
	l = strings.TrimSpace(l)
	if l == "" || strings.HasPrefix(l, "Receiving objects") || strings.HasPrefix(l, "Resolving deltas") || strings.HasPrefix(l, "Counting objects") ||
		strings.HasPrefix(l, "Compressing objects") || strings.HasPrefix(l, "remote: Counting") || strings.HasPrefix(l, "remote: Compressing") ||
		strings.HasPrefix(l, "remote: Enumerating") || strings.HasPrefix(l, "remote: Total") {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, l)
	if len(t.lines) > 12 {
		t.lines = t.lines[len(t.lines)-12:]
	}
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}

// maxLine es lo que se guarda de cada línea de git; lo demás de una línea más larga se descarta.
const maxLine = 4 << 10

// parseProgress parte la salida de git en líneas, tanto por salto de línea como por retorno de carro (así escribe git su progreso).
// Lee hasta el final pase lo que pase: si dejara de leer, git se quedaría escribiendo y la orden no terminaría nunca.
func parseProgress(r io.Reader, emit func(string)) {
	defer func() { _, _ = io.Copy(io.Discard, r) }()
	br := bufio.NewReader(r)
	line := make([]byte, 0, maxLine)
	flush := func() {
		if t := strings.TrimSpace(string(line)); t != "" {
			emit(t)
		}
		line = line[:0]
	}
	for {
		b, err := br.ReadByte()
		switch {
		case err != nil:
			flush()
			return
		case b == '\r' || b == '\n':
			flush()
		case len(line) < maxLine:
			line = append(line, b)
		}
	}
}

var pctRe = regexp.MustCompile(`^(?:remote: )?(Receiving objects|Resolving deltas|Counting objects|Compressing objects|Enumerating objects):\s+(\d+)%`)

// progressOf convierte una línea de progreso de git en un porcentaje global de la fase de clon (0 a 90): recibir objetos pesa
// casi todo, y resolver deltas el resto.
func progressOf(line string) (pct int, detail string, ok bool) {
	m := pctRe.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false
	}
	n, _ := strconv.Atoi(m[2])
	switch m[1] {
	case "Receiving objects":
		return n * 8 / 10, fmt.Sprintf("Recibiendo objetos: %d %%", n), true
	case "Resolving deltas":
		return 80 + n/10, fmt.Sprintf("Resolviendo deltas: %d %%", n), true
	case "Compressing objects":
		return 0, fmt.Sprintf("El servidor comprime los objetos: %d %%", n), true
	}
	return 0, "El servidor prepara los objetos", true
}

// classify traduce lo que dijo git a un fallo que se entiende.
// blockedFailure es lo que se dice cuando el servidor de git resultó estar (o redirigir) a la red interna.
func blockedFailure() *Failure {
	return &Failure{Code: CodeNetwork, Permanent: true, Msg: "Ese servidor de git está en una red interna, o redirige a ella. Quien administra la instalación lo puede permitir con JIGHUB_IMPORT_ALLOW_PRIVATE."}
}

func classify(out, branch string, hadToken bool) error {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "wiki doesn't exist"): // Gitea y Forgejo, con la wiki sin estrenar
		return &Failure{Code: CodeNotFound, Permanent: true, Msg: "Ese repositorio no tiene wiki."}
	case strings.Contains(low, "remote branch") && strings.Contains(low, "not found"):
		return &Failure{Code: CodeNotFound, Permanent: true, Msg: "La rama «" + branch + "» no existe en ese repositorio."}
	case strings.Contains(low, "authentication failed"), strings.Contains(low, "could not read username"), strings.Contains(low, "could not read password"),
		strings.Contains(low, "invalid username or password"), strings.Contains(low, "http basic: access denied"), strings.Contains(low, "returned error: 401"),
		strings.Contains(low, "returned error: 403"), strings.Contains(low, "permission denied"):
		if hadToken {
			return &Failure{Code: CodeAuth, Permanent: true, Msg: "El servidor de git rechazó el token: revisa que no haya vencido y que tenga permiso de lectura sobre ese repositorio. Pega uno nuevo y reanuda."}
		}
		return &Failure{Code: CodeAuth, Permanent: true, Msg: "Ese repositorio es privado o no existe. Si es privado, pega un token de acceso con permiso de lectura."}
	case strings.Contains(low, "repository not found"), strings.Contains(low, "returned error: 404"), strings.Contains(low, "not found"):
		if hadToken {
			return &Failure{Code: CodeNotFound, Permanent: true, Msg: "No existe ese repositorio, o el token no tiene permiso para verlo."}
		}
		return &Failure{Code: CodeNotFound, Permanent: true, Msg: "No existe ese repositorio. Si es privado, pega un token de acceso con permiso de lectura."}
	case strings.Contains(low, "could not resolve host"), strings.Contains(low, "timed out"), strings.Contains(low, "connection reset"),
		strings.Contains(low, "connection refused"), strings.Contains(low, "early eof"), strings.Contains(low, "unexpected disconnect"),
		strings.Contains(low, "the remote end hung up"), strings.Contains(low, "returned error: 5"), strings.Contains(low, "ssl"), strings.Contains(low, "tls"):
		return &Failure{Code: CodeNetwork, Msg: oculto(redCaida(low), lastLine(out))}
	case strings.Contains(low, "empty repository"), strings.Contains(low, "remote head refers to nonexistent ref"):
		return &Failure{Code: CodeEmpty, Permanent: true, Msg: "El repositorio no tiene confirmaciones todavía."}
	}
	return &Failure{Code: CodeGit, Msg: oculto(gitSinMotivo, lastLine(out))}
}

// Lo que dicen git, ssh o el sistema lleva rutas y direcciones del servidor: no se guarda ni se enseña (internal/motivo).
const gitSinMotivo = "git no pudo traer el repositorio. Revisa la dirección y la rama, y reanuda."

// oculto manda al registro el detalle de un fallo y devuelve lo que sí se le dice a la persona.
func oculto(say string, detail any) string {
	slog.Warn("importar o espejar: fallo de git o del servidor", "motivo", say, "detalle", detail)
	return say
}

// redCaida dice por qué no se pudo hablar con el servidor de git, a partir de lo que dijo git (en minúsculas).
func redCaida(low string) string {
	why := "se cortó la conexión"
	switch {
	case strings.Contains(low, "could not resolve"):
		why = "no se encontró la máquina"
	case strings.Contains(low, "timed out"):
		why = "tardó demasiado en responder"
	case strings.Contains(low, "connection refused"), strings.Contains(low, "no route to host"), strings.Contains(low, "network is unreachable"):
		why = "no aceptó la conexión"
	case strings.Contains(low, "ssl"), strings.Contains(low, "tls"):
		why = "falló la conexión segura"
	}
	return "No se pudo hablar con el servidor de git: " + why + ". Se reintenta solo; también puedes reanudar a mano."
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	if s == "" {
		return "sin detalle"
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// ---- lo que se lee del clon ----

// readEnv es el entorno con que se lee un clon.
func readEnv() []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
}

// stderrTail es lo que se guarda de lo que git diga al fallar.
const stderrTail = 4 << 10

func gitOut(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := gitsandbox.Command(ctx, repo, args...)
	cmd.Env = readEnv()
	stderr := gitsandbox.NewTail(stderrTail)
	cmd.Stderr = stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Topes de lo que se lee en flujo: una entrada (ruta, registro) y el total de una orden. Un árbol preparado para expandirse sin fin
// (la misma carpeta referida muchas veces) se corta aquí, antes de llenar la memoria y antes de que jig lo vea.
const (
	maxToken  = 64 << 10
	maxStream = 1 << 30
)

func tooComplex() *Failure {
	return &Failure{Code: CodeTooBig, Permanent: true, Msg: "El repositorio tiene demasiados archivos, rutas o confirmaciones para este servidor, o una estructura hecha para agotarlo: no se importa."}
}

// gitStream corre git y entrega su salida por trozos terminados en sep, sin guardarla.
func gitStream(ctx context.Context, repo string, sep byte, fn func(string) error, args ...string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := gitsandbox.Command(ctx, repo, args...)
	cmd.Env = readEnv()
	stderr := gitsandbox.NewTail(stderrTail)
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(out, maxToken)
	var total int
	var ferr error
	for ferr == nil {
		tok, err := r.ReadSlice(sep)
		if total += len(tok); errors.Is(err, bufio.ErrBufferFull) || total > maxStream {
			ferr = tooComplex()
			break
		}
		if len(tok) > 0 {
			ferr = fn(string(bytes.TrimSuffix(tok, []byte{sep})))
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && ferr == nil {
			ferr = err
		}
	}
	if ferr != nil {
		cancel()
		_ = cmd.Wait()
		return ferr
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// RepoInfo es lo que se sabe de un clon antes de importarlo.
type RepoInfo struct {
	Branch  string // rama que se importa
	Commits int    // confirmaciones de primer padre, que es lo que jig importa con historia
	Lang    Lang
	HasJig  bool // trae jig.toml
	Authors []Author
}

// Author es quien firmó confirmaciones, agrupado por correo.
type Author struct {
	Email   string
	Name    string
	Commits int
	First   time.Time
	Last    time.Time
}

// Inspect lee del clon la rama por defecto, cuántas confirmaciones importará jig, el lenguaje y los autores. `branch` vacío usa la rama a la
// que apunta HEAD del servidor de origen; así jig no adivina «main» o «master» por su cuenta.
func Inspect(ctx context.Context, repo, branch string) (RepoInfo, error) {
	info := RepoInfo{Branch: branch}
	if info.Branch == "" {
		out, err := gitOut(ctx, repo, "symbolic-ref", "--short", "HEAD")
		if err != nil {
			return info, &Failure{Code: CodeEmpty, Permanent: true, Msg: "El repositorio no tiene una rama con confirmaciones."}
		}
		info.Branch = strings.TrimSpace(string(out))
	}
	if _, err := gitOut(ctx, repo, "rev-parse", "-q", "--verify", info.Branch+"^{commit}"); err != nil {
		return info, &Failure{Code: CodeEmpty, Permanent: true, Msg: "La rama «" + info.Branch + "» no tiene confirmaciones."}
	}
	out, err := gitOut(ctx, repo, "rev-list", "--count", "--first-parent", info.Branch)
	if err != nil {
		return info, &Failure{Code: CodeGit, Msg: oculto("No se pudo contar las confirmaciones.", err)}
	}
	info.Commits, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	var files []string
	err = gitStream(ctx, repo, '\n', func(f string) error {
		if len(files) >= maxEntries {
			return tooComplex()
		}
		if f != "" {
			files = append(files, f)
		}
		return nil
	}, "ls-tree", "--name-only", info.Branch)
	var big *Failure
	switch {
	case errors.As(err, &big):
		return info, big
	case err == nil:
		info.Lang = DetectLang(files)
		for _, f := range files {
			info.HasJig = info.HasJig || f == "jig.toml"
		}
	}
	by := authorSet{}
	err = gitStream(ctx, repo, '\x1e', func(rec string) error { by.add(rec); return nil },
		"log", "--first-parent", "--format=%an%x1f%ae%x1f%at%x1e", info.Branch)
	switch {
	case errors.As(err, &big):
		return info, big
	case err == nil:
		info.Authors = by.list()
	}
	return info, nil
}

// maxAuthors y maxName acotan lo que se guarda de los autores de un repositorio ajeno.
const (
	maxAuthors = 20000
	maxName    = 200
)

// authorSet agrupa autores por correo a partir de registros «nombre \x1f correo \x1f fecha».
type authorSet map[string]*Author

func (by authorSet) add(rec string) {
	f := strings.Split(strings.TrimSpace(rec), "\x1f")
	if len(f) != 3 {
		return
	}
	email, name := strings.ToLower(strings.TrimSpace(f[1])), f[0]
	if email == "" || len(email) > maxName {
		return
	}
	if len(name) > maxName {
		name = strings.ToValidUTF8(name[:maxName], "")
	}
	secs, _ := strconv.ParseInt(f[2], 10, 64)
	t := time.Unix(secs, 0).UTC()
	a := by[email]
	if a == nil {
		if len(by) >= maxAuthors {
			return
		}
		a = &Author{Email: email, Name: name, First: t, Last: t}
		by[email] = a
	}
	a.Commits++
	if t.Before(a.First) {
		a.First = t
	}
	if t.After(a.Last) { // el nombre más reciente es el que vale
		a.Last, a.Name = t, name
	}
}

func (by authorSet) list() []Author {
	out := make([]Author, 0, len(by))
	for _, a := range by {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Commits != out[j].Commits {
			return out[i].Commits > out[j].Commits
		}
		return out[i].Email < out[j].Email
	})
	return out
}
