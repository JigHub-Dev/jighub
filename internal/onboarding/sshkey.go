package onboarding

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"jighub/internal/gitsandbox"
	"jighub/internal/motivo"
)

// Llaves de despliegue (docs/PROYECTOS.md). jighub genera un par Ed25519 por proyecto; la privada va cifrada en la base y solo toca el
// disco mientras git la usa.

// pinnedHosts son las claves de host que publican GitHub (api.github.com/meta) y GitLab.com (docs.gitlab.com/user/gitlab_com,
// «SSH host keys fingerprints»). Para el resto se guarda la que presente el servidor la primera vez.
const pinnedHosts = `github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl
github.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=
github.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=
gitlab.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAfuCHKVTjquxvt6CM6tdG4SLp1Btn/nOeHHE5UOzRdf
gitlab.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBFSMqzJeV9rUzU4kWitGjeR4PWSa29SPqJ1fVkhtj3Hw9xjLVXVYrU9QlYWrOLXBpQ6KWjbjTDTdDkoohFzgbEY=
gitlab.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCsj2bNKTBSpIYDEGk9KxsGh3mySTRgMtXL583qmBpzeQ+jqCMRgBqB98u3z++J1sKlXHWfM9dyhSevkMwSbhoR8XIq/U0tCNyokEi/ueaBMCvbcTHhO7FcwzY92WK4Yt0aGROY5qX2UKSeOvuP4D6TPqKF1onrSzH9bx9XUf2lEdWT/ia1NEKjunUqu1xOB/StKDHMoX4/OKyIzuS0q/T1zOATthvasJFoPrAjkohTyaDUz2LN5JoH839hViyEG82yB+MjcFV5MU3N1l1QL3cVUCh93xSaua1N85qivl+siMkPGbO5xR/En4iEY6K2XPASUEMaieWVNTRCtJ4S8H+9
`

// keyAAD separa la llave de los demás secretos de la misma fila.
func keyAAD(owner uuid.UUID) uuid.UUID { return uuid.NewSHA1(owner, []byte("ssh")) }

// newDeployKey genera un par Ed25519: la pública en formato authorized_keys y la privada (OpenSSH) ya cifrada para `owner`.
func (s *Service) newDeployKey(owner uuid.UUID, comment string) (public string, sealed []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", nil, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", nil, err
	}
	if sealed, err = s.seal(keyAAD(owner), string(pem.EncodeToMemory(block))); err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))) + " " + comment, sealed, nil
}

// SSHAvailable dice si hay cliente ssh: sin él no se puede importar por ssh.
func SSHAvailable() bool {
	_, err := exec.LookPath("ssh")
	return err == nil
}

// sshSession es la llave en disco mientras dura una operación de git, con las variables que la hacen usar.
type sshSession struct {
	env []string
	dir string
}

// Close borra la llave del disco. Se puede llamar más de una vez, y sobre nil.
func (a *sshSession) Close() {
	if a != nil {
		_ = os.RemoveAll(a.dir)
	}
}

func (s *Service) knownHostsDir() string {
	if s.SSHDir != "" {
		return s.SSHDir
	}
	return filepath.Join(s.WorkDir, "ssh")
}

// openSSH deja la llave de `owner` en una carpeta temporal (0700, archivo 0600) y arma el ssh que usará git para `u`: sin
// configuración de nadie, solo esa llave, contra la IP ya comprobada y con las claves de host que jighub conoce.
func (s *Service) openSSH(ctx context.Context, u *url.URL, owner uuid.UUID, sealed []byte) (*sshSession, error) {
	return s.openSSHWith(ctx, s.Policy, u, owner, sealed)
}

// openSSHWith es openSSH con las defensas de red de quien llama (el envío saliente usa las de los webhooks).
func (s *Service) openSSHWith(ctx context.Context, pol Policy, u *url.URL, owner uuid.UUID, sealed []byte) (*sshSession, error) {
	if !SSHAvailable() {
		return nil, &Failure{Code: CodeGit, Permanent: true, Msg: "Este servidor no tiene cliente ssh: pide a quien administra jighub que lo instale."}
	}
	key, err := s.open(keyAAD(owner), sealed)
	if err != nil {
		return nil, &Failure{Code: CodeAuth, Permanent: true, Msg: "No se pudo leer la llave guardada de este proyecto."}
	}
	ip, err := pol.pinIP(ctx, u.Hostname())
	if err != nil {
		return nil, &Failure{Code: CodeNetwork, Permanent: true, Msg: motivo.De(err, "No se encontró la máquina del servidor de git.")}
	}
	hosts := s.knownHostsDir()
	if err := os.MkdirAll(hosts, 0o700); err != nil {
		return nil, err
	}
	pinned := filepath.Join(hosts, "known_hosts_publicadas")
	if err := writeAtomic(pinned, []byte(pinnedHosts)); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(s.KeyDir, "jighub-ssh-")
	if err != nil {
		return nil, err
	}
	a := &sshSession{dir: dir}
	keyFile := filepath.Join(dir, "llave")
	if err := os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
		a.Close()
		return nil, err
	}
	alias := u.Hostname()
	if u.Port() != "" {
		alias = "[" + alias + "]:" + u.Port()
	}
	opts := []string{"IdentitiesOnly=yes", "IdentityAgent=none", "BatchMode=yes", "StrictHostKeyChecking=accept-new", "UpdateHostKeys=no",
		"CheckHostIP=no", "ConnectTimeout=20", "ServerAliveInterval=30", "ServerAliveCountMax=4", "HostName=" + ip.String(), "HostKeyAlias=" + alias,
		fmt.Sprintf(`UserKnownHostsFile="%s"`, filepath.Join(hosts, "known_hosts")), fmt.Sprintf(`GlobalKnownHostsFile="%s"`, pinned)}
	cmd := "ssh -F /dev/null -i " + shellQuote(keyFile)
	for _, o := range opts {
		cmd += " -o " + shellQuote(o)
	}
	a.env = append([]string{"GIT_SSH_COMMAND=" + cmd, "GIT_SSH_VARIANT=ssh"},
		gitsandbox.SSHVars(keyFile, pinned, filepath.Join(hosts, "known_hosts"), alias)...)
	return a, nil
}

// Una llave descifrada vive mientras git la usa. Si el proceso muere a la fuerza, se queda en la carpeta temporal: se barren las
// que pasan de keyMaxAge, al arrancar y cada hora. El margen es mayor que cualquier operación que la tenga abierta.
const keyMaxAge = 2 * time.Hour

// SweepKeys barre las llaves olvidadas hasta que ctx termine.
func (s *Service) SweepKeys(ctx context.Context) {
	for {
		s.sweepKeys(time.Now().Add(-keyMaxAge))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func (s *Service) sweepKeys(before time.Time) {
	dir := s.KeyDir
	if dir == "" {
		dir = os.TempDir()
	}
	old, _ := filepath.Glob(filepath.Join(dir, "jighub-ssh-*"))
	for _, path := range old {
		if info, err := os.Lstat(path); err == nil && info.IsDir() && info.ModTime().Before(before) {
			if err := os.RemoveAll(path); err != nil {
				slog.Warn("no se pudo borrar una llave temporal olvidada", "error", err)
			}
		}
	}
}

func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// sshLine es la línea que dice qué pasó: git remata con un consejo genérico («and the repository exists.») que no sirve.
func sshLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "ssh:") || strings.HasPrefix(t, "kex_exchange_identification") {
			return strings.TrimRight(t, ".")
		}
	}
	return lastLine(out)
}

// classifySSH traduce lo que dijeron git y ssh a un fallo que se entiende.
func classifySSH(out, branch string, u *url.URL) error {
	low := strings.ToLower(out)
	where, href := DeployKeyPlace(Remote(u))
	if href != "" {
		where += " (" + href + ")"
	}
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(low, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("remote host identification has changed", "host key verification failed"):
		return &Failure{Code: CodeHostKey, Permanent: true, Msg: "La clave del servidor «" + u.Hostname() + "» no es la que jighub conocía, así que no se conectó. Si el cambio es legítimo, quien administra jighub borra la línea de ese servidor en ssh/known_hosts, dentro de su carpeta de datos."}
	case has("remote branch") && has("not found"):
		return &Failure{Code: CodeNotFound, Permanent: true, Msg: "La rama «" + branch + "» no existe en ese repositorio."}
	case has("permission denied (", "permission denied, please", "too many authentication failures"):
		return &Failure{Code: CodeAuth, Permanent: true, Msg: "El servidor de git no aceptó la llave. Añade la clave pública en " + where + " y reanuda."}
	case has("repository not found", "does not appear to be a git repository", "could not be found or you don't have permission", "repository does not exist"):
		return &Failure{Code: CodeNotFound, Permanent: true, Msg: "No existe ese repositorio o la llave no está añadida en él. Revisa la dirección y añade la clave pública en " + where + "."}
	case has("could not resolve", "timed out", "connection refused", "connection reset", "connection closed", "no route to host", "network is unreachable", "early eof", "the remote end hung up", "unexpected disconnect"):
		return &Failure{Code: CodeNetwork, Msg: oculto(redCaida(low), sshLine(out))}
	case has("empty repository", "remote head refers to nonexistent ref"):
		return &Failure{Code: CodeEmpty, Permanent: true, Msg: "El repositorio no tiene confirmaciones todavía."}
	}
	return &Failure{Code: CodeGit, Msg: oculto(gitSinMotivo, sshLine(out))}
}
