package onboarding_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func TestPolicySSH(t *testing.T) {
	lookup := func(_ context.Context, host string) ([]net_IP, error) {
		switch host {
		case "interno.example":
			return []net_IP{net.ParseIP("10.1.2.3")}, nil
		case "doble.example": // una pública y una interna: basta la interna para rechazar
			return []net_IP{net.ParseIP("140.82.112.3"), net.ParseIP("127.0.0.1")}, nil
		}
		return []net_IP{net.ParseIP("140.82.112.3")}, nil
	}
	pub := onboarding.Policy{Lookup: lookup}
	ctx := context.Background()
	for in, want := range map[string]string{
		"git@github.com:acme/web.git":            "git@github.com:acme/web.git",
		"  git@GitHub.com:acme/web.git ":         "git@github.com:acme/web.git",
		"git@gitlab.com:g/s/p.git":               "git@gitlab.com:g/s/p.git",
		"ssh://git@github.com/acme/web.git":      "ssh://git@github.com/acme/web.git",
		"ssh://github.com:22/acme/web":           "ssh://git@github.com/acme/web",
		"ssh://ana@git.example.com:2222/r/x.git": "ssh://ana@git.example.com:2222/r/x.git",
		"deploy@git.example.com:/srv/repo.git":   "ssh://deploy@git.example.com/srv/repo.git",
	} {
		u, err := pub.CheckGit(ctx, in)
		if err != nil {
			t.Errorf("%q debía valer: %v", in, err)
			continue
		}
		if got := onboarding.Remote(u); got != want {
			t.Errorf("%q: quedó %q, se esperaba %q", in, got, want)
		}
		// Lo que se guarda vuelve a pasar la política igual.
		again, err := pub.CheckGit(ctx, onboarding.Remote(u))
		if err != nil || onboarding.Remote(again) != want {
			t.Errorf("%q no es estable: %v", want, err)
		}
	}
	for _, in := range []string{
		"ssh://-oProxyCommand=touch/a", "git@-oProxyCommand=touch:a/b", "-oProxyCommand=touch@github.com:a/b", "ssh://-u@github.com/a/b",
		"ssh://git@github.com/-x", "git@github.com:-x/y", "git@github.com:a/--upload-pack=touch", "ssh://git@github.com:0/a", "ssh://git@github.com:99999/a",
		"ssh://git:clave@github.com/a/b", "ssh://git@github.com/a?b=1", "ssh://git@github.com/", "git@github.com:a b", "git@github.com:a;rm", "git@github.com:$(id)",
		"ssh://git@git%20hub.com/a", "git@interno.example:a/b", "git@doble.example:a/b", "ssh://git@127.0.0.1/a/b", "ssh://git@[::1]/a/b",
		"ssh://git@169.254.169.254/a/b", "git://github.com/a/b", "file:///etc", "ext::sh -c id", "/etc/passwd",
	} {
		if u, err := pub.CheckGit(ctx, in); err == nil {
			t.Errorf("%q no debía valer (quedó %q)", in, onboarding.Remote(u))
		}
	}
	priv := onboarding.Policy{Lookup: lookup, AllowPrivate: true}
	if _, err := priv.CheckGit(ctx, "git@interno.example:a/b"); err != nil {
		t.Errorf("con JIGHUB_IMPORT_ALLOW_PRIVATE debía valer: %v", err)
	}
	if _, err := priv.CheckGit(ctx, "git@169.254.169.254:a/b"); err == nil {
		t.Error("una dirección de enlace local no vale ni con las privadas abiertas")
	}
	for in, want := range map[string]string{
		"git@github.com:acme/web.git":          "https://github.com/acme/web/settings/keys/new",
		"ssh://git@github.com/acme/web.git":    "https://github.com/acme/web/settings/keys/new",
		"git@gitlab.com:g/s/p.git":             "https://gitlab.com/g/s/p/-/settings/repository",
		"ssh://git@git.example.com:2222/r.git": "",
	} {
		if _, href := onboarding.DeployKeyPlace(in); href != want {
			t.Errorf("%q: enlace %q, se esperaba %q", in, href, want)
		}
	}
}

// testSSHD es un sshd efímero del usuario que corre las pruebas, en 127.0.0.1.
type testSSHD struct {
	t          *testing.T
	dir, user  string
	port       int
	cmd        *exec.Cmd
	authorized string
}

func startSSHD(t *testing.T) *testSSHD {
	t.Helper()
	const bin = "/usr/sbin/sshd"
	if _, err := os.Stat(bin); err != nil {
		t.Skip("sin sshd")
	}
	for _, p := range []string{"ssh", "ssh-keygen"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("sin " + p)
		}
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "jhs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &testSSHD{t: t, dir: dir, user: me.Username, port: l.Addr().(*net.TCPAddr).Port, authorized: filepath.Join(dir, "authorized_keys")}
	l.Close()
	// ForceCommand: corre lo que pida git con sh, sea cual sea la shell del usuario.
	d.write("serve.sh", "#!/bin/sh\nPATH=\"$PATH:"+os.Getenv("PATH")+"\"\nexec /bin/sh -c \"$SSH_ORIGINAL_COMMAND\"\n", 0o755)
	d.write("authorized_keys", "", 0o600)
	d.write("config", fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\nPidFile none\nStrictModes no\n"+
		"PasswordAuthentication no\nKbdInteractiveAuthentication no\nForceCommand %s\n",
		d.port, filepath.Join(dir, "host"), d.authorized, filepath.Join(dir, "serve.sh")), 0o600)
	d.newHostKey()
	d.start()
	t.Cleanup(d.stop)
	return d
}

func (d *testSSHD) write(name, content string, mode os.FileMode) {
	if err := os.WriteFile(filepath.Join(d.dir, name), []byte(content), mode); err != nil {
		d.t.Fatal(err)
	}
}

func (d *testSSHD) newHostKey() {
	key := filepath.Join(d.dir, "host")
	_ = os.Remove(key)
	_ = os.Remove(key + ".pub")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		d.t.Fatalf("ssh-keygen: %v %s", err, out)
	}
}

func (d *testSSHD) start() {
	var log strings.Builder
	d.cmd = exec.Command("/usr/sbin/sshd", "-D", "-e", "-f", filepath.Join(d.dir, "config"))
	d.cmd.Stderr = &log
	if err := d.cmd.Start(); err != nil {
		d.t.Skipf("sshd no arranca: %v", err)
	}
	for i := 0; i < 100; i++ {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(d.port), 100*time.Millisecond)
		if err == nil {
			c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	d.stop()
	d.t.Skipf("sshd no escucha: %s", log.String())
}

func (d *testSSHD) stop() {
	if d.cmd != nil && d.cmd.Process != nil {
		_ = d.cmd.Process.Kill()
		_ = d.cmd.Wait()
		d.cmd = nil
	}
}

func (d *testSSHD) url(path string) string {
	return fmt.Sprintf("ssh://%s@127.0.0.1:%d%s", d.user, d.port, path)
}

// allow añade la clave pública, como quien pega una deploy key.
func (d *testSSHD) allow(public string) { d.write("authorized_keys", public+"\n", 0o600) }

// sshDirs deja las llaves y known_hosts en carpetas de la prueba, para poder mirar qué queda en disco.
func sshDirs(t *testing.T, m *mirrorEnv) (keys string) {
	keys = t.TempDir()
	m.svc.KeyDir, m.svc.SSHDir = keys, t.TempDir()
	return keys
}

func noKeysOnDisk(t *testing.T, dir, when string) {
	t.Helper()
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%s: quedó una llave en disco (%d entradas)", when, len(left))
	}
}

func (m *mirrorEnv) startSSH(url, name string) store.ProjectImport {
	m.t.Helper()
	imp, err := m.svc.StartImport(m.ctx, m.caller(m.owner), onboarding.ImportRequest{Org: m.org, URL: url, Name: name, Visibility: "private", History: true})
	if err != nil {
		m.t.Fatal(err)
	}
	return imp
}

func (m *mirrorEnv) runImport(id store.ProjectImport) store.ProjectImport {
	m.t.Helper()
	m.drain()
	if err := m.svc.Run(rls.WithOrg(m.ctx, m.org.ID), id.ID, true); err != nil {
		m.t.Fatal(err)
	}
	return m.importState(id.ID)
}

func TestImportAndMirrorBySSH(t *testing.T) {
	m := newMirrorEnv(t)
	d := startSSHD(t)
	keys := sshDirs(t, m)
	url := d.url(filepath.Join(m.linearRepo(), "demo.git"))
	owner := m.caller(m.owner)

	if _, err := m.svc.StartImport(m.ctx, owner, onboarding.ImportRequest{Org: m.org, URL: url, Visibility: "private", Token: "no-va"}); err == nil {
		t.Fatal("por ssh no se admite token")
	}
	imp := m.startSSH(url, "demo")
	if imp.State != onboarding.StAwaitingKey || len(m.drain()) != 0 {
		t.Fatalf("debía esperar la llave sin encolar: %s", imp.State)
	}
	if !strings.HasPrefix(imp.SshPublicKey, "ssh-ed25519 ") || len(imp.SshKeySealed) == 0 || strings.Contains(string(imp.SshKeySealed), "PRIVATE KEY") {
		t.Fatalf("la llave no quedó como se esperaba: %q", imp.SshPublicKey)
	}
	noKeysOnDisk(t, keys, "antes de importar")

	// Sin añadir la clave: falla diciendo qué hacer y no deja nada en disco.
	if err := m.svc.LaunchImport(m.ctx, m.caller(m.reader), imp.ID); err == nil {
		t.Fatal("quien no la gestiona no la lanza")
	}
	if err := m.svc.LaunchImport(m.ctx, owner, imp.ID); err != nil {
		t.Fatal(err)
	}
	got := m.runImport(imp)
	if got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeAuth || !strings.Contains(got.Error, "clave pública") {
		t.Fatalf("sin la clave: %s %s %s", got.State, got.ErrorCode, got.Error)
	}
	if got.SshKeySealed == nil {
		t.Fatal("tras un fallo la llave se conserva para reanudar")
	}
	noKeysOnDisk(t, keys, "tras un fallo")

	d.allow(imp.SshPublicKey)
	if _, err := m.svc.Resume(m.ctx, owner, imp.ID, ""); err != nil {
		t.Fatal(err)
	}
	got = m.runImport(imp)
	if got.State != onboarding.StDone || got.ProjectID == nil {
		t.Fatalf("la importación no terminó: %s %s", got.State, got.Error)
	}
	if got.SshKeySealed != nil {
		t.Error("la importación terminada no conserva la llave")
	}
	noKeysOnDisk(t, keys, "tras importar")
	var err error
	if m.project, err = m.q.GetProjectByID(m.ctx, *got.ProjectID); err != nil {
		t.Fatal(err)
	}
	key, err := m.q.GetDeployKey(m.ctx, m.project.ID)
	if err != nil || key.PublicKey != imp.SshPublicKey {
		t.Fatalf("la llave no pasó al proyecto: %v", err)
	}

	// El espejo usa la misma llave, sin pegar nada más.
	mir := m.enable(url, "")
	if mir.Status != onboarding.MirrorActive || mir.Url != url {
		t.Fatalf("espejo: %s %s", mir.Status, mir.Url)
	}
	m.upstream("nuevo.txt", "hola\n", "añade nuevo.txt")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if now := m.mirror(mir.ID); now.Status != onboarding.MirrorActive || now.LastCount != 1 || now.Error != "" {
		t.Fatalf("no trajo el cambio: %s %d %s %s", now.Status, now.LastCount, now.PauseReason, now.Error)
	}
	noKeysOnDisk(t, keys, "tras sincronizar")

	if _, err := m.svc.Delete(m.ctx, owner, m.project, m.project.Slug, m.visto(m.project)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.q.GetDeployKey(m.ctx, m.project.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("al borrar el proyecto se borra su llave: %v", err)
	}
}

func TestSSHHostKeyChanged(t *testing.T) {
	m := newMirrorEnv(t)
	d := startSSHD(t)
	keys := sshDirs(t, m)
	imp := m.startSSH(d.url(filepath.Join(m.linearRepo(), "demo.git")), "demo")
	if err := m.svc.LaunchImport(m.ctx, m.caller(m.owner), imp.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.runImport(imp); got.ErrorCode != onboarding.CodeAuth {
		t.Fatalf("primer intento: %s %s", got.ErrorCode, got.Error)
	}
	d.stop()
	d.newHostKey()
	d.start()
	d.allow(imp.SshPublicKey)
	if _, err := m.svc.Resume(m.ctx, m.caller(m.owner), imp.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := m.runImport(imp); got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeHostKey {
		t.Fatalf("con otra clave de servidor no debía conectar: %s %s %s", got.State, got.ErrorCode, got.Error)
	}
	noKeysOnDisk(t, keys, "con la clave del servidor cambiada")
}

func TestSSHKeyIsErased(t *testing.T) {
	m := newMirrorEnv(t)
	if !onboarding.SSHAvailable() {
		t.Skip("sin ssh")
	}
	sshDirs(t, m)
	owner := m.caller(m.owner)

	// Descartar antes de lanzar.
	a := m.startSSH("ssh://git@127.0.0.1:1/a/uno.git", "uno")
	if err := m.svc.Cancel(m.ctx, owner, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.importState(a.ID); got.State != onboarding.StCanceled || got.SshKeySealed != nil {
		t.Fatalf("descartada: %s, llave %v", got.State, got.SshKeySealed != nil)
	}

	// Descartar tras un fallo.
	b := m.startSSH("ssh://git@127.0.0.1:1/a/dos.git", "dos")
	if err := m.svc.LaunchImport(m.ctx, owner, b.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.runImport(b); got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeNetwork {
		t.Fatalf("sin servidor: %s %s %s", got.State, got.ErrorCode, got.Error)
	}
	if err := m.svc.Cancel(m.ctx, owner, b.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.importState(b.ID); got.State != onboarding.StCanceled || got.SshKeySealed != nil {
		t.Fatalf("descartada tras fallar: %s", got.State)
	}
	if _, err := m.svc.Resume(m.ctx, owner, b.ID, ""); err == nil {
		t.Error("una descartada no se reanuda")
	}

	// Un día esperando la clave: se descarta sola.
	c := m.startSSH("ssh://git@127.0.0.1:1/a/tres.git", "tres")
	m.svc.Sweep(m.ctx)
	if got := m.importState(c.ID); got.State != onboarding.StAwaitingKey {
		t.Fatalf("recién creada: %s", got.State)
	}
	m.svc.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	m.svc.Sweep(m.ctx)
	if got := m.importState(c.ID); got.State != onboarding.StCanceled || got.SshKeySealed != nil {
		t.Fatalf("vencida: %s", got.State)
	}
}

func TestMirrorBySSHWithoutKey(t *testing.T) {
	m := newMirrorEnv(t)
	d := startSSHD(t)
	keys := sshDirs(t, m)
	repo := filepath.Join(m.linearRepo(), "demo.git")
	// Un proyecto que ya tiene la historia del origen y ninguna llave: importado por ssh y sin la suya.
	imp := m.startSSH(d.url(repo), "demo")
	d.allow(imp.SshPublicKey)
	if err := m.svc.LaunchImport(m.ctx, m.caller(m.owner), imp.ID); err != nil {
		t.Fatal(err)
	}
	got := m.runImport(imp)
	if got.State != onboarding.StDone {
		t.Fatalf("importación: %s %s", got.State, got.Error)
	}
	var err error
	if m.project, err = m.q.GetProjectByID(m.ctx, *got.ProjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.Pool.Exec(rls.WithOrg(m.ctx, m.org.ID), "DELETE FROM project_deploy_keys WHERE project_id = $1", m.project.ID); err != nil {
		t.Fatal(err)
	}
	m.queued = nil
	mir := m.enable(d.url(repo), "")
	if mir.Status != onboarding.MirrorPaused || mir.PauseReason != onboarding.PauseKey || len(m.queued) != 0 {
		t.Fatalf("sin llave debía nacer pausado: %s %s, en cola %d", mir.Status, mir.PauseReason, len(m.queued))
	}
	public, ok, err := m.svc.DeployKey(m.ctx, m.project.ID)
	if err != nil || !ok || public == imp.SshPublicKey {
		t.Fatalf("debía tener una llave nueva: %v %v", ok, err)
	}
	d.allow(public)
	if err := m.svc.ResumeMirror(m.ctx, m.caller(m.owner), m.project, "no-va"); err == nil {
		t.Fatal("por ssh no se admite token")
	}
	if err := m.svc.ResumeMirror(m.ctx, m.caller(m.owner), m.project, ""); err != nil {
		t.Fatal(err)
	}
	m.upstream("otro.txt", "x\n", "añade otro.txt")
	if err := m.run(mir.ID, true); err != nil {
		t.Fatal(err)
	}
	if now := m.mirror(mir.ID); now.Status != onboarding.MirrorActive || now.LastCount != 1 {
		t.Fatalf("no trajo el cambio: %s %d %s %s", now.Status, now.LastCount, now.PauseReason, now.Error)
	}
	noKeysOnDisk(t, keys, "tras sincronizar")
}
