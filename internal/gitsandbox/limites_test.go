package gitsandbox

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Cada cosa con la que un repositorio traído podría sacar de su carpeta a quien lo lee.
func TestCheckRepoRechazaSalidas(t *testing.T) {
	put := func(rel, body string) func(string) error {
		return func(repo string) error {
			p := filepath.Join(repo, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			return os.WriteFile(p, []byte(body), 0o644)
		}
	}
	for name, plant := range map[string]func(string) error{
		"commondir":       put("commondir", "../../otro.git\n"),
		"gitdir":          put("gitdir", "../../otro.git\n"),
		"un .git":         put(".git", "gitdir: ../../otro.git\n"),
		"un .GIT dentro":  put("refs/.GIT", "x"),
		"alternates":      put("objects/info/alternates", "/var/lib/jighub-importaciones/x/objects\n"),
		"config.worktree": put("config.worktree", "[core]\n"),
		"include":         put("config", "[core]\n\tbare = true\n[include]\n\tpath = ../../x\n"),
		"includeIf":       put("config", "[includeIf \"gitdir:/\"]\n\tpath = x\n"),
		"worktree":        put("config", "[core] worktree = /\n"),
		"enlace":          func(repo string) error { return os.Symlink("/etc", filepath.Join(repo, "refs")) },
		"tubería":         func(repo string) error { return syscall.Mkfifo(filepath.Join(repo, "packed-refs"), 0o644) },
	} {
		repo := filepath.Join(t.TempDir(), "repo.git")
		if err := put("config", "[core]\n\tbare = true\n[remote \"origin\"]\n\turl = https://x/y\n")(repo); err != nil {
			t.Fatal(err)
		}
		if err := CheckRepo(repo); err != nil {
			t.Fatalf("un repositorio normal: %v", err)
		}
		if err := plant(repo); err != nil {
			t.Fatal(err)
		}
		if err := CheckRepo(repo); err == nil {
			t.Errorf("%s: tenía que rechazarlo", name)
		}
	}
}

// fakeGit pone en el PATH un «git» que es ese guion de sh.
func fakeGit(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	Configure("", false)
}

// Quien lee la tubería la deja a medias: Wait vuelve igual, no se queda git escribiendo a nadie.
func TestWaitNoDependeDelLector(t *testing.T) {
	fakeGit(t, "head -c 8000000 /dev/zero >&2")
	cmd := Command(context.Background(), t.TempDir(), "fetch")
	out, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Wait no vuelve")
	}
}

// Una salida sin fin no llena la memoria: se corta.
func TestOutputConTope(t *testing.T) {
	fakeGit(t, "exec cat /dev/zero")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := Command(ctx, t.TempDir(), "log").Output(); !errors.Is(err, ErrTooMuch) {
		t.Fatalf("era ErrTooMuch: %v", err)
	}
}

func TestColaYConocidas(t *testing.T) {
	tail := NewTail(8)
	for _, s := range []string{"abcdef", "ghij", strings.Repeat("x", 100) + "final"} {
		_, _ = tail.Write([]byte(s))
	}
	if got := tail.String(); got != "xxxfinal" {
		t.Errorf("cola: %q", got)
	}
	known := []byte("uno ssh-ed25519 AAAA\ndos ssh-ed25519 BBBB\n")
	if got := string(knownFor("dos", known)); got != "dos ssh-ed25519 BBBB\n" {
		t.Errorf("solo la máquina de este trabajo: %q", got)
	}
}
