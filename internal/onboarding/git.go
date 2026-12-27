package onboarding

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"jighub/internal/gitsandbox"
	"jighub/internal/netguard"
)

// Failure es un fallo de git o de jig que ya se entiende: lleva un código estable, el mensaje para la persona y si reintentar
// puede servir. Un fallo sin remedio (token malo, repositorio que no existe, nombre repetido) no se reintenta solo.
type Failure struct {
	Code      string
	Msg       string
	Permanent bool
}

func (f *Failure) Error() string { return f.Msg }

// Códigos de fallo.
const (
	CodeAuth     = "auth"           // el repositorio pide credenciales o el token no alcanza
	CodeNotFound = "no_existe"      // el repositorio o la rama no existen
	CodeNetwork  = "red"            // no se pudo hablar con el servidor de git
	CodeTooBig   = "grande"         // el repositorio pasa el tope de tamaño
	CodeJigd     = "jigd"           // jigd rechazó o no respondió
	CodeGit      = "git"            // otro fallo de git
	CodeHostKey  = "clave_servidor" // la clave de host ssh no es la conocida
	CodeMoved    = "movido"         // el servidor redirige y con token no se le sigue
)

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
}

// watch mide cada sizeCheck la carpeta que git está llenando, hasta que se cierre done, y llama a stop si pasa de max bytes (0:
// sin tope) o si en idle (0: sin plazo) no llegó al ritmo mínimo.
func watch(dir string, max int64, idle time.Duration, done <-chan struct{}, stop func()) *gitWatch {
	g := &gitWatch{}
	if max <= 0 && idle <= 0 {
		return g
	}
	go func() {
		t := time.NewTicker(sizeCheck)
		defer t.Stop()
		var size int64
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
				if n >= size+need || (!started && n >= size+idleBytes) {
					size, moved, started = n, now, true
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

// transport son los `-c` de git y su entorno para hablar con un origen: https por el proxy de netguard, o ssh con la llave ya puesta.
type transport struct {
	args, env    []string
	proxy        *netguard.Proxy
	u            *url.URL
	token        string // vacío: sin credencial (o por ssh)
	allowPrivate bool
	// withFiles: el destino no dio después los archivos que se dejaron sin bajar, y se le mira con ellos.
	withFiles bool
}

func newTransport(u *url.URL, token string, sshEnv []string, allowHTTP, allowPrivate bool) (*transport, error) {
	t := &transport{args: []string{"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "credential.helper="}, env: gitEnv(), u: u, allowPrivate: allowPrivate}
	if u.Scheme == "ssh" {
		if len(sshEnv) == 0 {
			return nil, errors.New("falta la llave ssh") // idioma: no, error interno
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
	s = strings.ReplaceAll(s, token, "«token»") // idioma: no (se guarda en el envío)
	for _, user := range []string{"x-access-token", "oauth2", "x-token-auth"} {
		s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte(user+":"+token)), "«token»") // idioma: no (se guarda en el envío)
	}
	return s
}

// blockedFailure es lo que se dice cuando el servidor de git resultó estar (o redirigir) a la red interna.
func blockedFailure() *Failure {
	return &Failure{Code: CodeNetwork, Permanent: true, Msg: "Ese servidor de git está en una red interna, o redirige a ella. Quien administra la instalación lo puede permitir con JIGHUB_IMPORT_ALLOW_PRIVATE."} // idioma: no (se guarda en el envío)
}

// oculto manda al registro el detalle de un fallo y devuelve lo que sí se le dice a la persona.
func oculto(say string, detail any) string {
	slog.Warn("envío: fallo de git o del servidor", "motivo", say, "detalle", detail)
	return say
}

// redCaida dice por qué no se pudo hablar con el servidor de git, a partir de lo que dijo git (en minúsculas).
func redCaida(low string) string {
	why := "se cortó la conexión" // idioma: no (se guarda en el envío)
	switch {
	case strings.Contains(low, "could not resolve"):
		why = "no se encontró la máquina" // idioma: no (se guarda en el envío)
	case strings.Contains(low, "timed out"):
		why = "tardó demasiado en responder" // idioma: no (se guarda en el envío)
	case strings.Contains(low, "connection refused"), strings.Contains(low, "no route to host"), strings.Contains(low, "network is unreachable"): // idioma: no (se guarda en el envío)
		why = "no aceptó la conexión" // idioma: no (se guarda en el envío)
	case strings.Contains(low, "ssl"), strings.Contains(low, "tls"):
		why = "falló la conexión segura" // idioma: no (se guarda en el envío)
	}
	return "No se pudo hablar con el servidor de git: " + why + ". Se reintenta solo; también puedes reanudar a mano." // idioma: no (se guarda en el envío)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	if s == "" {
		return "sin detalle" // idioma: no, va al registro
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

// stderrTail es lo que se guarda de lo que git diga al fallar.
const stderrTail = 4 << 10

// gitRun corre git en un repositorio, con el entorno limpio de siempre. `extraEnv` y `stdin` son opcionales.
func gitRun(ctx context.Context, repo string, extraEnv []string, stdin string, args ...string) (string, error) {
	cmd := gitsandbox.Command(ctx, repo, args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0"}, extraEnv...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	stderr := gitsandbox.NewTail(stderrTail)
	cmd.Stderr = stderr
	stdout, err := cmd.Output()
	if err != nil {
		name := "?"
		if len(args) > 0 {
			name = args[0]
			if name == "-c" && len(args) > 2 {
				name = args[2]
			}
		}
		return "", fmt.Errorf("git %s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return string(stdout), nil
}
