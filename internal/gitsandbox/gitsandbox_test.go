package gitsandbox

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// servicio levanta el lado aislado en este proceso, sin encierro (eso se prueba en confine_linux_test.go y en el ensayo).
func servicio(t *testing.T) (root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir, err := os.MkdirTemp("", "gs") // corta: la ruta de un socket Unix tiene tope
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(dir, "raiz")
	for _, d := range []string{"importaciones", "espejos"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Root: root, confine: func([]string) error { return nil }}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _ = srv.Serve(context.Background(), c) }()
		}
	}()
	Configure(sock, true)
	t.Cleanup(func() { Configure("", false); ln.Close(); os.RemoveAll(dir) })
	return root
}

func origen(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=a", "-c", "user.email=a@b", "commit", "-q", "--allow-empty", "-m", "uno"}} {
		if out, err := exec.Command("git", append([]string{"-C", src}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return src
}

func TestIsolatedFetchAndRead(t *testing.T) {
	root, src := servicio(t), origen(t)
	ctx := context.Background()
	repo := filepath.Join(root, "importaciones", "x", "repo.git")
	if err := Command(ctx, repo, "init", "--bare", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	cmd := Command(ctx, repo, "-c", "protocol.file.allow=always", "fetch", "-q", src, "main:main")
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	log := Command(ctx, repo, "log", "--format=%s", "main")
	out, err := log.Output()
	if err != nil || strings.TrimSpace(string(out)) != "uno" {
		t.Fatalf("log: %q %v", out, err)
	}
	// La entrada estándar llega, y el fallo de git vuelve como fallo, con lo que dijo.
	cat := Command(ctx, repo, "cat-file", "--batch-check")
	cat.Stdin = strings.NewReader("main\n")
	if out, err = cat.Output(); err != nil || !strings.Contains(string(out), " commit ") {
		t.Fatalf("cat-file: %q %v", out, err)
	}
	bad := Command(ctx, repo, "rev-parse", "--verify", "nada")
	var stderr strings.Builder
	bad.Stderr = &stderr
	if err := bad.Run(); err == nil || stderr.Len() == 0 {
		t.Fatalf("se esperaba un fallo con mensaje: %v %q", err, stderr.String())
	}
}

func TestOutsideRootIsRefused(t *testing.T) {
	root := servicio(t)
	outside := filepath.Join(t.TempDir(), "r.git")
	link := filepath.Join(root, "espejos", "enlace.git")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{outside, link, filepath.Join(root, "r.git"), root + "/espejos/../../r.git"} {
		if err := Command(context.Background(), repo, "init", "--bare", "-q").Run(); err == nil {
			t.Errorf("%s: se aceptó", repo)
		}
	}
}

func TestCancelKillsGit(t *testing.T) {
	root := servicio(t)
	repo := filepath.Join(root, "espejos", "c.git")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := Command(ctx, repo, "init", "--bare", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	cmd := Command(ctx, repo, "-c", "alias.duerme=!sleep 60", "duerme")
	start := time.Now()
	if err := cmd.Run(); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 20*time.Second {
		t.Fatalf("no se canceló: %v en %s", err, time.Since(start))
	}
}

func TestCloudWithoutSandboxRefuses(t *testing.T) {
	Configure("", true)
	t.Cleanup(func() { Configure("", false) })
	if Ready() {
		t.Fatal("en cloud sin socket no está listo")
	}
	if err := Command(context.Background(), t.TempDir(), "version").Run(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("corrió git sin aislar: %v", err)
	}
}

func TestCheckRepo(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "objects", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CheckRepo(repo); err != nil {
		t.Fatal(err)
	}
	alt := filepath.Join(repo, "objects", "info", "alternates")
	if err := os.WriteFile(alt, []byte("/otro\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if CheckRepo(repo) == nil {
		t.Error("alternates")
	}
	_ = os.Remove(alt)
	if err := os.Symlink("/etc", filepath.Join(repo, "refs")); err != nil {
		t.Fatal(err)
	}
	if CheckRepo(repo) == nil {
		t.Error("enlace")
	}
}

func TestMergeKnownHostsOnlyAddsTheContactedHost(t *testing.T) {
	dir := t.TempDir()
	known, pinned := filepath.Join(dir, "known_hosts"), filepath.Join(dir, "publicadas")
	if err := os.WriteFile(pinned, []byte("github.com ssh-ed25519 AAAA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seen := []byte("otra.test ssh-ed25519 AAAA\ngithub.com ssh-ed25519 BBBB\nmio.test ssh-ed25519 CCCC\n")
	for range 2 {
		if err := mergeKnownHosts(known, pinned, "mio.test", seen); err != nil {
			t.Fatal(err)
		}
		if err := mergeKnownHosts(known, pinned, "github.com", seen); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(known)
	if err != nil || string(got) != "mio.test ssh-ed25519 CCCC\n" {
		t.Fatalf("%q %v", got, err)
	}
}

// Con safe.bareRepository=explicit, que Git 3 trae puesto, el repositorio de un trabajo se nombra: aislado y sin aislar.
func TestBareRepositoryIsNamed(t *testing.T) {
	root := servicio(t)
	explicit := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.bareRepository", "GIT_CONFIG_VALUE_0=explicit"}
	ctx := context.Background()
	repo := filepath.Join(root, "importaciones", "x", "repo.git")
	if err := Command(ctx, repo, "init", "--bare", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	for _, isolated := range []bool{true, false} {
		if !isolated {
			Configure("", false)
		}
		cmd := Command(ctx, repo, "rev-parse", "--is-bare-repository")
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, explicit...)
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "true" {
			t.Errorf("isolated %v: %q %v", isolated, out, err)
		}
	}
}
