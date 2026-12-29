package onboarding

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// conGit3 pone delante un git con los valores de fábrica de Git 3: SHA-256, reftable y safe.bareRepository=explicit.
func conGit3(t *testing.T) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("sin git o sin sh")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nexport GIT_DEFAULT_HASH=\"${GIT_DEFAULT_HASH:-sha256}\" GIT_DEFAULT_REF_FORMAT=\"${GIT_DEFAULT_REF_FORMAT:-reftable}\"\n" +
		"exec '" + git + "' -c safe.bareRepository=explicit \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// La historia que da jig lleva SHA-1: el repositorio del envío se hace SHA-1 aunque git traiga otra cosa de fábrica, y se
// puede usar aunque git no lo tome de la carpeta.
func TestElRepositorioDelEnvioDiceSuFormato(t *testing.T) {
	conGit3(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "envio.git")
	if err := newPushRepo(ctx, dir); err != nil {
		t.Fatal(err)
	}
	format, err := gitRun(ctx, dir, nil, "", "rev-parse", "--show-object-format")
	if err != nil || strings.TrimSpace(format) != "sha1" {
		t.Fatalf("formato: %q %v", format, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "reftable")); err == nil {
		t.Error("las referencias deben ir en archivos")
	}
}
