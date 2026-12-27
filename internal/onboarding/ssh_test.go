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

// noKeysOnDisk comprueba que la llave privada solo estuvo en disco mientras git la usaba.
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

func TestPushMirrorBySSH(t *testing.T) {
	p := newPushEnv(t)
	d := startSSHD(t)
	keys := t.TempDir()
	p.svc.KeyDir, p.svc.SSHDir = keys, t.TempDir()
	owner := p.caller(p.owner)
	req := onboarding.PushMirrorRequest{Project: p.project, URL: d.url(p.bare), Branch: "main", Token: "no-va"}
	if _, err := p.svc.EnablePushMirror(p.ctx, owner, req); err == nil {
		t.Fatal("por ssh no se admite token")
	}
	req.Token = ""
	m, err := p.svc.EnablePushMirror(p.ctx, owner, req)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != onboarding.MirrorPaused || m.PauseReason != onboarding.PauseKey || len(p.sent) != 0 {
		t.Fatalf("debía esperar la llave sin encolar: %s %s, en cola %d", m.Status, m.PauseReason, len(p.sent))
	}
	public, ok, err := p.svc.DeployKey(p.ctx, p.project.ID)
	if err != nil || !ok || !strings.HasPrefix(public, "ssh-ed25519 ") {
		t.Fatalf("sin llave del proyecto: %q %v %v", public, ok, err)
	}
	key, err := p.q.GetDeployKey(p.ctx, p.project.ID)
	if err != nil || len(key.KeySealed) == 0 || strings.Contains(string(key.KeySealed), "PRIVATE KEY") {
		t.Fatalf("la llave privada no quedó sellada: %v", err)
	}
	retry := func() store.ProjectPushMirror {
		t.Helper()
		if err := p.svc.RetryPushMirror(p.ctx, owner, p.project, ""); err != nil {
			t.Fatal(err)
		}
		p.push(m.ID)
		return p.row()
	}

	// Sin añadir la clave en el destino: se para diciendo qué hacer y no deja nada en disco.
	if got := retry(); got.PauseReason != onboarding.CodeAuth || !strings.Contains(got.Error, "llave del proyecto") {
		t.Fatalf("sin la clave: %s %s %s", got.Status, got.PauseReason, got.Error)
	}
	noKeysOnDisk(t, keys, "tras un fallo")

	d.allow(public)
	got := retry()
	if got.Status != onboarding.MirrorActive || got.Error != "" || got.LastHead == "" {
		t.Fatalf("no envió por ssh: %s %s %s", got.Status, got.PauseReason, got.Error)
	}
	if head := git(t, p.bare, nil, "rev-parse", "main"); head != got.LastHead {
		t.Fatalf("el destino quedó en %s; se anotó %s", head, got.LastHead)
	}
	noKeysOnDisk(t, keys, "tras enviar")

	// El servidor cambia de clave: no se conecta.
	d.stop()
	d.newHostKey()
	d.start()
	p.jd.srv.Land(p.project.JigdProject, "", "tercero", map[string]string{"otro.txt": "x\n"})
	if after := retry(); after.Status != onboarding.MirrorPaused || after.PauseReason != onboarding.CodeHostKey || after.LastHead != got.LastHead {
		t.Fatalf("con otra clave de servidor no debía conectar: %s %s %s", after.Status, after.PauseReason, after.Error)
	}
	noKeysOnDisk(t, keys, "con la clave del servidor cambiada")

	if _, err := p.svc.Delete(p.ctx, owner, p.project, p.project.Slug, p.visto(p.project)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.q.GetDeployKey(p.ctx, p.project.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("al borrar el proyecto se borra su llave: %v", err)
	}
}

// La llave es para enviar: en ningún servidor se pide solo de lectura.
func TestDeployKeyPlaceAsksForWriting(t *testing.T) {
	for _, raw := range []string{"git@github.com:a/b.git", "git@gitlab.com:a/b.git", "ssh://git@gitea.example/a/b.git"} {
		if where, _ := onboarding.DeployKeyPlace(raw); !strings.Contains(where, "con permiso de escritura") && !strings.Contains(where, "marcando «Allow write access»") {
			t.Errorf("%s: %s", raw, where)
		}
	}
}
